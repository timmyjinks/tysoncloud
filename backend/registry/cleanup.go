package registry

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
)

const quietPeriod = 15 * time.Minute

type Cleanup struct {
	Storage  Storage
	Delete   bool
	Images   func(context.Context) ([]string, error)
	Services func(context.Context) ([]string, error)
	Now      func() time.Time
}

func (c Cleanup) Run(ctx context.Context) error {
	contents, err := c.Storage.Read()
	if err != nil {
		return fmt.Errorf("nothing deleted, couldn't read the registry: %w", err)
	}
	services, err := c.Services(ctx)
	if err != nil {
		return fmt.Errorf("nothing deleted, couldn't list the services: %w", err)
	}
	images, err := c.Images(ctx)
	if err != nil {
		return fmt.Errorf("nothing deleted, couldn't list the images in use: %w", err)
	}

	decisions := plan(contents.Manifests, newUsage(images), services, c.Now())
	var remove []decision
	used := false
	for _, d := range decisions {
		used = used || d.reason == reasonInUse
		if !d.keep {
			remove = append(remove, d)
		}
	}
	slices.SortStableFunc(remove, func(a, b decision) int { return cmp.Compare(len(b.Children), len(a.Children)) })
	reclaimable := unreferenced(contents.BlobSizes, decisions)
	c.report(contents, decisions, len(remove), reclaimable)

	if len(remove) > 0 && !used {
		return errors.New("nothing deleted: none of the registry's images is in use, which suggests that the cluster or database is the wrong one")
	}
	if !c.Delete {
		slog.Info("report only, nothing was deleted. Set REGISTRY_CLEANUP_DELETE to true to delete")
		return nil
	}
	if idle := c.Now().Sub(contents.LastWrite); idle < quietPeriod {
		slog.Info("nothing deleted: a build may be pushing. The next run tries again", "last_write", contents.LastWrite)
		return nil
	}
	for _, d := range remove {
		if err := ctx.Err(); err != nil {
			return err
		}
		removed, err := c.Storage.Remove(d.Manifest)
		if err != nil {
			return fmt.Errorf("delete %s@%s: %w", d.Repo, d.Digest, err)
		}
		if !removed {
			slog.Info("stopped: an image was pushed during the run. The next run tries again", "image", d.name(), "digest", d.Digest)
			return nil
		}
		slog.Info("deleted", "image", d.name(), "digest", d.Digest)
	}
	if reclaimable == 0 {
		return nil
	}
	if err := c.Storage.RequestGC(); err != nil {
		return fmt.Errorf("request garbage collection: %w", err)
	}
	slog.Info("requested garbage collection, the registry restarts to run it")
	return nil
}

func (c Cleanup) report(contents Contents, decisions []decision, remove int, reclaimable int64) {
	for _, d := range decisions {
		action := "keep"
		if !d.keep {
			action = "delete"
			if !c.Delete {
				action = "would delete"
			}
		}
		slog.Info(action, "image", d.name(), "digest", d.Digest, "pushed", d.Pushed.UTC().Format(time.RFC3339), "reason", d.reason)
	}
	var total int64
	for _, size := range contents.BlobSizes {
		total += size
	}
	slog.Info("summary", "keep", len(decisions)-remove, "delete", remove, "registry_mb", total>>20, "reclaimable_mb", reclaimable>>20, "delete_enabled", c.Delete)
}

func (m Manifest) name() string {
	tags := make([]string, len(m.Tags))
	for i, tag := range m.Tags {
		tags[i] = tag.Name
	}
	if len(tags) == 0 {
		return m.Repo
	}
	return m.Repo + ":" + strings.Join(tags, ",")
}

func unreferenced(sizes map[string]int64, decisions []decision) int64 {
	referenced := map[string]bool{}
	for _, d := range decisions {
		if d.keep {
			for _, blob := range d.Blobs {
				referenced[blob] = true
			}
		}
	}
	var bytes int64
	for digest, size := range sizes {
		if !referenced[digest] {
			bytes += size
		}
	}
	return bytes
}

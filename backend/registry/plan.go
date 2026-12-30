package registry

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	keepPerService = 3
	minAge         = 24 * time.Hour
)

const (
	reasonInUse      = "in use"
	reasonAgeUnknown = "push time unknown"
	reasonTooNew     = "pushed in the last 24 hours"
	reasonNewest     = "one of the service's newest 3"
	reasonChild      = "part of a kept image"

	reasonUntagged       = "untagged and unused"
	reasonPreview        = "unused preview"
	reasonServiceDeleted = "unused and the service is deleted"
	reasonOld            = "unused and not one of the service's newest 3"
)

var previewTag = regexp.MustCompile(`^pr-\d+-`)

type usage struct {
	tags    map[string]bool
	digests map[string]bool
}

func newUsage(images []string) usage {
	u := usage{tags: map[string]bool{}, digests: map[string]bool{}}
	for _, image := range images {
		u.add(image)
	}
	return u
}

func (u usage) add(image string) {
	name, digest, pinned := strings.Cut(strings.TrimSpace(image), "@")
	if pinned {
		u.digests[digest] = true
	}
	if digestPattern.MatchString(name) {
		u.digests[name] = true
		return
	}
	if host, path, ok := strings.Cut(name, "/"); ok && (host == "localhost" || strings.ContainsAny(host, ".:")) {
		name = path
	}
	if !strings.Contains(name, ":") {
		if pinned {
			return
		}
		name += ":latest"
	}
	u.tags[name] = true
}

func (u usage) includes(m Manifest) bool {
	if u.digests[m.Digest] || u.digests[m.Config] {
		return true
	}
	for _, tag := range m.Tags {
		if u.tags[m.Repo+":"+tag.Name] {
			return true
		}
	}
	return slices.ContainsFunc(m.Children, func(child string) bool { return u.digests[child] })
}

type decision struct {
	Manifest
	keep   bool
	reason string
}

func plan(manifests []Manifest, inUse usage, services []string, now time.Time) []decision {
	byRepo := map[string][]*decision{}
	decisions := make([]decision, len(manifests))
	for i, m := range manifests {
		d := &decisions[i]
		d.Manifest = m
		byRepo[m.Repo] = append(byRepo[m.Repo], d)
		switch {
		case inUse.includes(m):
			d.keep, d.reason = true, reasonInUse
		case m.Pushed.Unix() <= 0:
			d.keep, d.reason = true, reasonAgeUnknown
		case now.Sub(m.Pushed) < minAge:
			d.keep, d.reason = true, reasonTooNew
		case len(m.Tags) == 0:
			d.reason = reasonUntagged
		case !hasBuildTag(m):
			d.reason = reasonPreview
		case !slices.Contains(services, m.Repo):
			d.reason = reasonServiceDeleted
		default:
			d.reason = reasonOld
		}
	}

	for repo, images := range byRepo {
		if slices.Contains(services, repo) {
			keepNewest(images)
		}
		keepChildren(images)
	}
	return decisions
}

func hasBuildTag(m Manifest) bool {
	return slices.ContainsFunc(m.Tags, func(tag Tag) bool { return !previewTag.MatchString(tag.Name) })
}

func keepNewest(images []*decision) {
	builds := slices.DeleteFunc(slices.Clone(images), func(d *decision) bool { return !hasBuildTag(d.Manifest) })
	slices.SortStableFunc(builds, func(a, b *decision) int { return b.Pushed.Compare(a.Pushed) })
	for _, d := range builds[:min(keepPerService, len(builds))] {
		if !d.keep {
			d.keep, d.reason = true, reasonNewest
		}
	}
}

func keepChildren(images []*decision) {
	byDigest := map[string]*decision{}
	var kept []*decision
	for _, d := range images {
		byDigest[d.Digest] = d
		if d.keep {
			kept = append(kept, d)
		}
	}
	for len(kept) > 0 {
		parent := kept[0]
		kept = kept[1:]
		for _, digest := range parent.Children {
			if child := byDigest[digest]; child != nil && !child.keep {
				child.keep, child.reason = true, reasonChild
				kept = append(kept, child)
			}
		}
	}
}

package registry

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const host = "10.43.208.127:5000/"

var now = time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

type fixture struct {
	t *testing.T
	Storage
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	return fixture{t: t, Storage: Storage{Root: t.TempDir()}}
}

func (f fixture) write(path, content string, at time.Time) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) blob(content string) string {
	f.t.Helper()
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(content)))
	f.write(f.blobPath(digest), content, now.Add(-1000*time.Hour))
	return digest
}

func (f fixture) manifest(repo string, content any, age time.Duration, tags ...string) string {
	f.t.Helper()
	raw, err := json.Marshal(content)
	if err != nil {
		f.t.Fatal(err)
	}
	digest := f.blob(string(raw))
	f.write(filepath.Join(f.revisionDir(repo, digest), "link"), digest, now.Add(-age))
	for _, tag := range tags {
		f.tag(repo, tag, digest, age)
	}
	return digest
}

func (f fixture) tag(repo, tag, digest string, age time.Duration) {
	f.t.Helper()
	f.write(filepath.Join(f.manifestDir(repo), "tags", tag, "current/link"), digest, now.Add(-age))
}

type object = map[string]any

func (f fixture) image(repo, content string, age time.Duration, tags ...string) string {
	f.t.Helper()
	return f.manifest(repo, object{
		"config": object{"digest": f.blob("config " + content)},
		"layers": []object{{"digest": f.blob("shared layer")}, {"digest": f.blob("layer " + content)}},
	}, age, tags...)
}

func (f fixture) index(repo string, children []string, age time.Duration, tags ...string) string {
	f.t.Helper()
	manifests := []object{}
	for _, child := range children {
		manifests = append(manifests, object{"digest": child})
	}
	return f.manifest(repo, object{"manifests": manifests}, age, tags...)
}

func (f fixture) cleanup(images ...string) Cleanup {
	return Cleanup{
		Storage:  f.Storage,
		Delete:   true,
		Images:   func(context.Context) ([]string, error) { return images, nil },
		Services: func(context.Context) ([]string, error) { return []string{"svc-a", "svc-b"}, nil },
		Now:      func() time.Time { return now },
	}
}

func (f fixture) left() map[string]string {
	f.t.Helper()
	contents, err := f.Read()
	if err != nil {
		f.t.Fatal(err)
	}
	left := map[string]string{}
	for _, m := range contents.Manifests {
		left[m.Repo+"@"+m.Digest] = m.name()
	}
	return left
}

func (f fixture) expect(want ...string) {
	f.t.Helper()
	got := f.left()
	for _, key := range want {
		if _, ok := got[key]; !ok {
			f.t.Errorf("%s was deleted", key)
		}
		delete(got, key)
	}
	for key, name := range got {
		f.t.Errorf("%s (%s) was kept", name, key)
	}
}

func (f fixture) gcRequested() bool {
	f.t.Helper()
	_, err := os.Stat(filepath.Join(f.Root, gcRequestFile))
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	return err == nil
}

func (f fixture) run(c Cleanup) {
	f.t.Helper()
	if err := c.Run(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
}

const day = 24 * time.Hour

func TestKeepsNewestThreeAndWhatIsInUse(t *testing.T) {
	f := newFixture(t)
	inUse := f.image("svc-a", "1", 9*day, "aaaaaa1")
	f.image("svc-a", "2", 8*day, "aaaaaa2")
	f.image("svc-a", "3", 7*day, "aaaaaa3")
	newest := []string{
		f.image("svc-a", "4", 6*day, "aaaaaa4"),
		f.image("svc-a", "5", 5*day, "aaaaaa5"),
		f.image("svc-a", "6", 4*day, "aaaaaa6"),
	}
	other := f.image("svc-b", "7", 90*day, "bbbbbb1")

	f.run(f.cleanup(host + "svc-a:aaaaaa1"))

	f.expect("svc-a@"+inUse, "svc-a@"+newest[0], "svc-a@"+newest[1], "svc-a@"+newest[2], "svc-b@"+other)
	if !f.gcRequested() {
		t.Error("no garbage collection was requested")
	}
}

func TestKeepsImageInUseByAnotherService(t *testing.T) {
	for name, ref := range map[string]string{
		"another registry address": "registry.tc-system.svc.cluster.local:5000/svc-deleted:ccccccc",
		"stored in the database":   host + "svc-deleted:ccccccc",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			promoted := f.image("svc-deleted", "1", 90*day, "ccccccc")
			f.image("svc-deleted", "2", 80*day, "ddddddd")
			f.run(f.cleanup("nginx:1", ref))
			f.expect("svc-deleted@" + promoted)
		})
	}
}

func TestSharedDigestIsKeptWithAllItsTags(t *testing.T) {
	f := newFixture(t)
	shared := f.image("svc-deleted", "1", 90*day, "old", "deployed")
	f.image("svc-deleted", "2", 90*day, "other")
	f.run(f.cleanup(host + "svc-deleted:deployed"))
	f.expect("svc-deleted@" + shared)
	if got := f.left()["svc-deleted@"+shared]; got != "svc-deleted:deployed,old" {
		t.Errorf("tags left: %s", got)
	}
}

func TestSharedDigestCountsOnceTowardsTheNewestThree(t *testing.T) {
	f := newFixture(t)
	first := f.image("svc-a", "1", 9*day, "aaaaaa1")
	second := f.image("svc-a", "2", 8*day, "aaaaaa2")
	third := f.image("svc-a", "3", 7*day, "aaaaaa3", "latest", "aaaaaa4")
	f.image("svc-a", "0", 10*day, "aaaaaa0")
	f.run(f.cleanup(host + "svc-a:latest"))
	f.expect("svc-a@"+first, "svc-a@"+second, "svc-a@"+third)
}

func TestKeepsDigestRunningAfterItsTagMoved(t *testing.T) {
	f := newFixture(t)
	running := f.image("svc-a", "1", 9*day)
	f.image("svc-a", "2", 8*day)
	latest := f.image("svc-a", "3", 7*day, "latest")
	f.run(f.cleanup(host+"svc-a:latest", host+"svc-a@"+running))
	f.expect("svc-a@"+running, "svc-a@"+latest)
}

func TestKeepsImageRunningByConfigDigest(t *testing.T) {
	f := newFixture(t)
	running := f.image("svc-deleted", "1", 9*day)
	f.image("svc-deleted", "2", 9*day)
	f.run(f.cleanup(f.blob("config 1")))
	f.expect("svc-deleted@" + running)
}

func TestDeletesPreviewsThatAreNotInUse(t *testing.T) {
	f := newFixture(t)
	build := f.image("svc-a", "1", 90*day, "aaaaaa1")
	open := f.image("svc-a", "2", 9*day, "pr-7-bbbbbb2")
	f.image("svc-a", "3", 8*day, "pr-7-bbbbbb3")
	f.image("svc-a", "4", 7*day, "pr-8-bbbbbb4")
	promoted := f.image("svc-a", "5", 6*day, "pr-9-bbbbbb5", "bbbbbb5")
	f.run(f.cleanup(host + "svc-a:pr-7-bbbbbb2"))
	f.expect("svc-a@"+build, "svc-a@"+open, "svc-a@"+promoted)
}

func TestKeepsYoungAndUnknownAge(t *testing.T) {
	f := newFixture(t)
	used := f.image("svc-deleted", "1", 90*day, "used")
	young := f.image("svc-deleted", "2", 23*time.Hour, "young")
	youngUntagged := f.image("svc-deleted", "3", 23*time.Hour)
	retagged := f.image("svc-deleted", "4", 90*day)
	f.tag("svc-deleted", "retagged", retagged, time.Hour)
	epoch := f.image("svc-deleted", "5", now.Sub(time.Unix(0, 0)), "epoch")
	future := f.image("svc-deleted", "6", -day, "future")
	f.image("svc-deleted", "7", 25*time.Hour, "old")

	decisions := planFixture(t, f, host+"svc-deleted:used")
	for digest, reason := range map[string]string{used: reasonInUse, young: reasonTooNew, youngUntagged: reasonTooNew, retagged: reasonTooNew, epoch: reasonAgeUnknown, future: reasonTooNew} {
		if d := decisions[digest]; !d.keep || d.reason != reason {
			t.Errorf("%s: keep=%v reason=%q, want %q", d.name(), d.keep, d.reason, reason)
		}
	}
	if len(decisions) != 7 || kept(decisions) != 6 {
		t.Errorf("kept %d of %d", kept(decisions), len(decisions))
	}
}

func planFixture(t *testing.T, f fixture, images ...string) map[string]decision {
	t.Helper()
	contents, err := f.Read()
	if err != nil {
		t.Fatal(err)
	}
	decisions := map[string]decision{}
	for _, d := range plan(contents.Manifests, newUsage(images), []string{"svc-a"}, now) {
		decisions[d.Digest] = d
	}
	return decisions
}

func kept(decisions map[string]decision) int {
	n := 0
	for _, d := range decisions {
		if d.keep {
			n++
		}
	}
	return n
}

func TestIndexKeepsItsChildren(t *testing.T) {
	f := newFixture(t)
	amd64 := f.image("svc-deleted", "amd64", 90*day)
	attestation := f.image("svc-deleted", "attestation", 90*day)
	nested := f.index("svc-deleted", []string{attestation}, 90*day)
	index := f.index("svc-deleted", []string{amd64, nested, f.blob("platform that was never pushed")}, 90*day, "used")
	shared := f.image("svc-deleted", "shared", 90*day)
	f.index("svc-deleted", []string{shared, amd64}, 90*day, "unused")

	f.run(f.cleanup(host + "svc-deleted:used"))

	f.expect("svc-deleted@"+index, "svc-deleted@"+amd64, "svc-deleted@"+nested, "svc-deleted@"+attestation)
}

func TestKeepsIndexWhenOnlyItsChildRuns(t *testing.T) {
	f := newFixture(t)
	amd64 := f.image("svc-deleted", "amd64", 90*day)
	arm64 := f.image("svc-deleted", "arm64", 90*day)
	index := f.index("svc-deleted", []string{amd64, arm64}, 90*day, "tag")
	f.run(f.cleanup(host + "svc-deleted@" + amd64))
	f.expect("svc-deleted@"+index, "svc-deleted@"+amd64, "svc-deleted@"+arm64)
}

func unusedImages(t *testing.T) (fixture, []string) {
	f := newFixture(t)
	return f, []string{
		"svc-deleted@" + f.image("svc-deleted", "1", 90*day, "used"),
		"svc-deleted@" + f.image("svc-deleted", "2", 90*day, "unused"),
		"svc-deleted@" + f.image("svc-deleted", "3", 90*day, "pr-1-aaaaaaa"),
	}
}

func TestReportOnlyDeletesNothing(t *testing.T) {
	f, all := unusedImages(t)
	c := f.cleanup(host + "svc-deleted:used")
	c.Delete = false
	f.run(c)
	f.expect(all...)
	if f.gcRequested() {
		t.Error("garbage collection was requested")
	}
}

func TestFailedReadsDeleteNothing(t *testing.T) {
	failed := errors.New("unavailable")
	for name, breakIt := range map[string]func(*testing.T, fixture, *Cleanup){
		"cluster or database images": func(_ *testing.T, f fixture, c *Cleanup) {
			c.Images = func(context.Context) ([]string, error) { return []string{host + "svc-deleted:used"}, failed }
		},
		"services": func(_ *testing.T, f fixture, c *Cleanup) {
			c.Services = func(context.Context) ([]string, error) { return nil, failed }
		},
		"manifest that isn't JSON": func(t *testing.T, f fixture, _ *Cleanup) {
			f.manifest("svc-a", "text", 90*day, "broken")
		},
		"missing manifest": func(t *testing.T, f fixture, _ *Cleanup) {
			if err := os.Remove(f.blobPath(f.image("svc-a", "x", 90*day, "broken"))); err != nil {
				t.Fatal(err)
			}
		},
		"half-written tag": func(t *testing.T, f fixture, _ *Cleanup) {
			f.tag("svc-a", "broken", "", 90*day)
		},
		"missing volume": func(_ *testing.T, f fixture, c *Cleanup) {
			c.Storage.Root = filepath.Join(f.Root, "missing")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, all := unusedImages(t)
			c := f.cleanup(host + "svc-deleted:used")
			breakIt(t, f, &c)
			if err := c.Run(t.Context()); err == nil {
				t.Fatal("the run succeeded")
			}
			for _, key := range all {
				repo, digest, _ := strings.Cut(key, "@")
				if _, err := os.Stat(filepath.Join(f.revisionDir(repo, digest), "link")); err != nil {
					t.Errorf("%s: %v", key, err)
				}
			}
			if f.gcRequested() {
				t.Error("garbage collection was requested")
			}
		})
	}
}

func TestDeletesNothingWhenNoImageIsInUse(t *testing.T) {
	f, all := unusedImages(t)
	if err := f.cleanup("nginx:1").Run(t.Context()); err == nil {
		t.Fatal("the run succeeded")
	}
	f.expect(all...)
}

func TestWaitsWhileABuildPushes(t *testing.T) {
	f, all := unusedImages(t)
	f.write(filepath.Join(f.repositories(), "svc-a/_uploads/1/data"), "partial layer", now.Add(-time.Minute))
	f.run(f.cleanup(host + "svc-deleted:used"))
	f.expect(all...)
	if f.gcRequested() {
		t.Error("garbage collection was requested")
	}
}

func TestStopsWhenAnImageIsPushedDuringTheRun(t *testing.T) {
	f := newFixture(t)
	used := f.image("svc-deleted", "used", 90*day, "used")
	child := f.image("svc-deleted", "child", 90*day)
	index := f.index("svc-deleted", []string{child}, 90*day, "unused")
	c := f.cleanup()
	c.Images = func(context.Context) ([]string, error) {
		f.index("svc-deleted", []string{child}, time.Second, "unused")
		return []string{host + "svc-deleted:used"}, nil
	}
	f.run(c)
	f.expect("svc-deleted@"+used, "svc-deleted@"+index, "svc-deleted@"+child)
	if f.gcRequested() {
		t.Error("garbage collection was requested")
	}
}

func TestCollectsLeftoverBlobsOnlyOnce(t *testing.T) {
	f := newFixture(t)
	f.image("svc-a", "1", 90*day, "aaaaaa1")
	c := f.cleanup(host + "svc-a:aaaaaa1")
	f.run(c)
	if f.gcRequested() {
		t.Fatal("garbage collection was requested with nothing to collect")
	}
	f.blob("layer of a failed push")
	f.run(c)
	if !f.gcRequested() {
		t.Fatal("no garbage collection was requested")
	}
}

func TestEmptyRegistry(t *testing.T) {
	f := newFixture(t)
	f.run(f.cleanup())
	if f.gcRequested() {
		t.Error("garbage collection was requested")
	}
}

func TestImageReferences(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	u := newUsage([]string{
		"localhost/a:1", "registry:5000/b", "nested/c:2", host + "d:3@" + digest, "docker.io/e@" + digest, " " + host + "f:4 ",
	})
	var tags []string
	for tag := range u.tags {
		tags = append(tags, tag)
	}
	slices.Sort(tags)
	if want := []string{"a:1", "b:latest", "d:3", "f:4", "nested/c:2"}; !slices.Equal(tags, want) {
		t.Errorf("tags %v, want %v", tags, want)
	}
	if len(u.digests) != 1 || !u.digests[digest] {
		t.Errorf("digests %v", u.digests)
	}
}

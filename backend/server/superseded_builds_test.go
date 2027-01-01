package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	gh "github.com/timmyjinks/tysoncloud/github"
	"github.com/timmyjinks/tysoncloud/store"
)

type heldBuild struct {
	ctx    context.Context
	req    gh.BuildRequest
	finish chan error
}

func (b *heldBuild) builds(svc store.GithubServicesTable, tag string) bool {
	return strings.HasSuffix(b.req.ImageTag, "/"+svc.ResourceName+":"+tag)
}

type heldBuilds chan *heldBuild

func holdBuilds(t *testing.T, ts *testServer) heldBuilds {
	held := make(heldBuilds, 16)
	ended := make(chan struct{})
	t.Cleanup(func() { close(ended) })
	ts.app.build = func(ctx context.Context, req gh.BuildRequest) (gh.Build, error) {
		b := &heldBuild{ctx, req, make(chan error, 1)}
		held <- b
		select {
		case err := <-b.finish:
			return gh.Build{Image: req.ImageTag, Commit: "commit-of-" + req.ImageTag[strings.LastIndex(req.ImageTag, ":")+1:]}, err
		case <-ended:
			return gh.Build{}, errors.New("the test ended")
		}
	}
	return held
}

func (h heldBuilds) next(t *testing.T) *heldBuild {
	t.Helper()
	select {
	case b := <-h:
		return b
	case <-time.After(20 * time.Second):
		t.Fatal("timed out waiting for a build to start")
		return nil
	}
}

func (b *heldBuild) waitCancelled(t *testing.T) {
	t.Helper()
	select {
	case <-b.ctx.Done():
	case <-time.After(20 * time.Second):
		t.Fatalf("the build of %s wasn't cancelled", b.req.ImageTag)
	}
}

func (ts *testServer) push(t *testing.T, commit string) {
	t.Helper()
	ts.webhook(t, "push", fmt.Sprintf(`{"ref":"refs/heads/main","after":%q,"repository":{"id":%d,"full_name":"me/app"},"installation":{"id":%d}}`, commit, ts.number, ts.number), http.StatusAccepted)
}

func (ts *testServer) githubService(t *testing.T, name, connectionId string) store.GithubServicesTable {
	t.Helper()
	svc, err := ts.store.CreateGithubService(ts.user, ts.project.Id, "", name, connectionId, "me/app", ts.number, ".", "main", nil, 3000, true)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func (ts *testServer) current(t *testing.T, id string) store.GithubServicesTable {
	t.Helper()
	svc, err := ts.store.GetGithubServiceById(id)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func (ts *testServer) buildLog(id string) string {
	sub, _, lines := ts.app.Github.SubscribeBuildLogs(id)
	defer ts.app.Github.UnsubscribeBuildLogs(id, sub)
	return strings.Join(lines, "\n")
}

func (ts *testServer) waitSuperseded(t *testing.T, id, tag string) {
	t.Helper()
	eventually(t, "the build log says that "+tag+" was superseded", func() bool {
		return strings.Contains(ts.buildLog(id), "superseded: a newer commit replaced the build of "+tag)
	})
}

func (ts *testServer) waitUnclaimed(t *testing.T) {
	t.Helper()
	eventually(t, "every claim is released", func() bool {
		return ts.app.claims.Active() == 0
	})
}

func TestIntegrationNewerPushCancelsBuild(t *testing.T) {
	ts := newTestServer(t)
	svc := ts.githubService(t, "app", ts.connection(t).Id)
	held := holdBuilds(t, ts)

	ts.push(t, "one")
	failing := held.next(t)
	ts.push(t, "two")
	failing.waitCancelled(t)
	finished := held.next(t)
	failing.finish <- failing.ctx.Err()
	ts.waitSuperseded(t, svc.Id, "one")

	ts.push(t, "three")
	finished.waitCancelled(t)
	newest := held.next(t)
	finished.finish <- nil
	ts.waitSuperseded(t, svc.Id, "two")

	if got := ts.image(t, svc.Namespace, svc.ResourceName); got != "" {
		t.Errorf("a superseded build deployed %q", got)
	}
	if got := ts.current(t, svc.Id); got.Status != "building" || got.CommitSHA != "" {
		t.Errorf("status = %q, commit = %q while the newest build runs", got.Status, got.CommitSHA)
	}
	if log := ts.buildLog(svc.Id); strings.Contains(log, "failed") {
		t.Errorf("the build log calls a superseded build a failure:\n%s", log)
	}

	newest.finish <- nil
	eventually(t, "the newest push is deployed", func() bool { return ts.current(t, svc.Id).CommitSHA == "commit-of-three" })
	if got := ts.image(t, svc.Namespace, svc.ResourceName); !strings.HasSuffix(got, ":three") {
		t.Errorf("running %q, want the newest push", got)
	}
	ts.waitUnclaimed(t)
}

func TestIntegrationOldPushReachesNextServiceLate(t *testing.T) {
	ts := newTestServer(t)
	conn := ts.connection(t)
	a, b := ts.githubService(t, "a", conn.Id), ts.githubService(t, "b", conn.Id)
	held := holdBuilds(t, ts)

	ts.push(t, "old")
	oldFirst := held.next(t)
	if oldFirst.builds(b, "old") {
		a, b = b, a
	}
	ts.push(t, "new")
	newer, remaining := held.next(t), 1
	if newer.builds(a, "new") {
		newer.finish <- nil
		newer, remaining = held.next(t), 0
	}
	if !newer.builds(b, "new") {
		t.Fatalf("built %s, want the newer push to reach %s first", newer.req.ImageTag, b.Name)
	}

	oldFirst.finish <- nil
	ts.waitSuperseded(t, a.Id, "old")
	ts.waitSuperseded(t, b.Id, "old")
	if newer.ctx.Err() != nil {
		t.Error("the old push cancelled the newer build")
	}
	newer.finish <- nil
	for range remaining {
		held.next(t).finish <- nil
	}
	eventually(t, "the newer push is deployed to both", func() bool {
		return ts.current(t, a.Id).CommitSHA == "commit-of-new" && ts.current(t, b.Id).CommitSHA == "commit-of-new"
	})
	ts.waitUnclaimed(t)
	for _, svc := range []store.GithubServicesTable{a, b} {
		if got := ts.image(t, svc.Namespace, svc.ResourceName); !strings.HasSuffix(got, ":new") {
			t.Errorf("%s runs %q, want the newer push", svc.Name, got)
		}
	}
	if len(held) != 0 {
		t.Errorf("%d more builds were started", len(held))
	}
}

func TestIntegrationSupersededBuildKeepsOtherServices(t *testing.T) {
	ts := newTestServer(t)
	conn := ts.connection(t)
	a, b := ts.githubService(t, "a", conn.Id), ts.githubService(t, "b", conn.Id)
	held := holdBuilds(t, ts)

	ts.push(t, "one")
	first := held.next(t)
	if first.builds(b, "one") {
		a, b = b, a
	}
	branch := "develop"
	if _, err := ts.store.UpdateGithubService(b.Id, ts.user, b.Name, nil, b.Port, &branch, nil); err != nil {
		t.Fatal(err)
	}
	ts.push(t, "two")
	first.waitCancelled(t)
	first.finish <- first.ctx.Err()

	for range 2 {
		held.next(t).finish <- nil
	}
	eventually(t, "both services are deployed", func() bool {
		return ts.current(t, a.Id).CommitSHA == "commit-of-two" && ts.current(t, b.Id).CommitSHA == "commit-of-one"
	})
	ts.waitUnclaimed(t)
}

func TestIntegrationPushKeepsBuildWithAnEdit(t *testing.T) {
	ts := newTestServer(t)
	svc := ts.githubService(t, "app", ts.connection(t).Id)
	held := holdBuilds(t, ts)

	go ts.app.buildGithubServiceFromGit(svc, ts.number, "main", map[string][]byte{"EDITED": []byte("yes")})
	edit := held.next(t)
	ts.push(t, "one")
	pushed := held.next(t)
	ts.push(t, "two")
	pushed.waitCancelled(t)
	if edit.ctx.Err() != nil {
		t.Fatal("a push cancelled the build of an edit")
	}
	edit.finish <- nil
	eventually(t, "the edit is deployed", func() bool { return ts.current(t, svc.Id).CommitSHA == "commit-of-latest" })
	if got := ts.env(t, svc.Namespace, svc.ResourceName)["EDITED"]; got != "yes" {
		t.Errorf("edited variable = %q", got)
	}
}

func TestIntegrationNewerCommitCancelsPreviewBuild(t *testing.T) {
	ts := newTestServer(t)
	svc := ts.githubService(t, "app", ts.connection(t).Id)
	held := holdBuilds(t, ts)
	repo := "me/app-" + ts.suffix
	commit := func(action, sha string) {
		t.Helper()
		ts.webhook(t, "pull_request", fmt.Sprintf(`{"action":%q,"number":7,"pull_request":{"head":{"ref":"feature","sha":%q,"repo":{"full_name":%q}}},"repository":{"id":%d,"full_name":%q},"installation":{"id":%d}}`, action, sha, repo, ts.number, repo, ts.number), http.StatusOK)
	}

	commit("opened", "one")
	failing := held.next(t)
	commit("synchronize", "two")
	failing.waitCancelled(t)
	finished := held.next(t)
	copies, err := ts.store.GetPreviewServicesByRepoPR(ts.number, 7)
	if err != nil || len(copies) != 1 {
		t.Fatalf("copies = %v, %v, want one", copies, err)
	}
	preview := copies[0]
	failing.finish <- failing.ctx.Err()
	ts.waitSuperseded(t, preview.Id, "one")

	commit("synchronize", "three")
	finished.waitCancelled(t)
	newest := held.next(t)
	if !newest.builds(svc, "pr-7-three") {
		t.Fatalf("built %s", newest.req.ImageTag)
	}
	finished.finish <- nil
	ts.waitSuperseded(t, preview.Id, "two")

	if got := ts.image(t, preview.Namespace, preview.ResourceName); got != "" {
		t.Errorf("a superseded build deployed %q", got)
	}
	if got := ts.current(t, preview.Id).Status; got != "building" {
		t.Errorf("status = %q while the newest build runs", got)
	}
	if errs := snapshotPreviewErrors(ts.number, 7, copies); len(errs) != 0 {
		t.Errorf("recorded preview errors %v", errs)
	}

	newest.finish <- nil
	eventually(t, "the newest commit is deployed", func() bool { return ts.current(t, preview.Id).CommitSHA == "commit-of-pr-7-three" })
	if _, err := ts.store.UpdateGithubServiceStatusById(preview.Id, "running"); err != nil {
		t.Fatal(err)
	}
	ts.waitUnclaimed(t)
	for _, comment := range githubAPI.posted(repo) {
		if strings.Contains(comment, "failed") {
			t.Errorf("the comment calls a superseded build a failure:\n%s", comment)
		}
	}
}

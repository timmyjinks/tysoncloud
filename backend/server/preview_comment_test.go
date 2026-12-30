package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/timmyjinks/tysoncloud/config"
	gh "github.com/timmyjinks/tysoncloud/github"
	"github.com/timmyjinks/tysoncloud/store"
)

func githubApp(t *testing.T) *gh.Service {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return gh.NewService(config.Github{AppID: "1", AppPrivateKey: string(pemKey), WebhookSecret: "whsec"}, config.Registry{URL: "registry:5000"})
}

func previewCommentTracked(repoId int64, prNumber int) bool {
	previewCommentMu.Lock()
	defer previewCommentMu.Unlock()
	_, ok := previewComments[fmt.Sprintf("%d:%d", repoId, prNumber)]
	return ok
}

func wantCalls(t *testing.T, what, repo string, want ...string) {
	t.Helper()
	if got := githubAPI.takeCalls(repo); !reflect.DeepEqual(got, want) {
		t.Errorf("%s: calls = %q, want %q", what, got, want)
	}
}

func TestPreviewCommentIsWrittenWithoutLookups(t *testing.T) {
	const repoId, pr = int64(990010), 7
	repo := fmt.Sprintf("me/comment-writes-%d", time.Now().UnixNano())
	t.Cleanup(func() { forgetPreviewComment(repoId, pr) })
	app := &Application{Github: gh.NewService(config.Github{}, config.Registry{})}
	marker := previewMarker(repoId, pr)
	write := func(text string) {
		comment := lockPreviewComment(repoId, pr)
		defer comment.Unlock()
		app.patchPreviewMainComment(context.Background(), "token", repo, pr, comment, marker, marker+text)
	}
	find, post, patch := "GET issues/7", "POST issues/7", "PATCH issues/comments"

	write("one")
	wantCalls(t, "first write", repo, find, post)
	write("two")
	wantCalls(t, "second write", repo, patch)

	githubAPI.deleteComment(repo, 1)
	write("three")
	wantCalls(t, "deleted comment", repo, patch, find, post)
	write("four")
	wantCalls(t, "after recreating it", repo, patch)
	if got := githubAPI.posted(repo); !reflect.DeepEqual(got, []string{"", marker + "four"}) {
		t.Errorf("comments = %q", got)
	}

	forgetPreviewComment(repoId, pr)
	write("five")
	wantCalls(t, "after a restart", repo, find, patch)

	app.markPreviewTornDown(context.Background(), "token", repoId, repo, pr)
	wantCalls(t, "tear-down", repo, patch)
	githubAPI.deleteComment(repo, 2)
	app.markPreviewTornDown(context.Background(), "token", repoId, repo, pr)
	wantCalls(t, "tear-down of a deleted comment", repo, patch, find)
}

func TestPreviewCommentShowsTheNewestHead(t *testing.T) {
	const repoId, number = int64(990011), 7
	t.Cleanup(func() { forgetPreviewComment(repoId, number) })
	at := func(sha string, minute int) pullRequest {
		return pullRequest{RepoId: repoId, Number: number, HeadSHA: sha, HeadAt: time.Date(2026, 1, 1, 0, minute, 0, 0, time.UTC)}
	}
	want := func(what string, pr pullRequest, sha string) {
		t.Helper()
		comment := lockPreviewComment(repoId, number)
		defer comment.Unlock()
		if got := comment.newestHead(pr); got != sha {
			t.Errorf("%s: head = %q, want %q", what, got, sha)
		}
	}
	notePreviewHead(at("old", 1))
	notePreviewHead(at("new", 2))
	want("older deploy finishing late", at("old", 1), "new")
	notePreviewHead(at("old", 1))
	want("webhooks out of order", at("old", 1), "new")
	notePreviewHead(at("same-second", 2))
	want("pushes in the same second", at("new", 2), "same-second")

	forgetPreviewComment(repoId, number)
	want("unknown head", at("old", 1), "old")
	want("newer deploy", at("new", 2), "new")
	want("older deploy again", at("old", 1), "new")
}

func TestPreviewCommentLock(t *testing.T) {
	const repoId = int64(990012)
	other := lockPreviewComment(repoId, 2)
	defer func() {
		other.forget()
		other.Unlock()
	}()
	holders, total := 0, 0
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			comment := lockPreviewComment(repoId, 1)
			defer comment.Unlock()
			holders++
			if holders != 1 {
				t.Errorf("%d holders of one pull request's lock", holders)
			}
			total++
			holders--
			if i%3 == 0 {
				comment.forget()
			}
		})
	}
	wg.Wait()
	if total != 50 {
		t.Errorf("total = %d, want 50", total)
	}
	forgetPreviewComment(repoId, 1)
	if previewCommentTracked(repoId, 1) {
		t.Error("the pull request is still tracked")
	}
}

func TestInstallationWebhooksForgetTheToken(t *testing.T) {
	app := &Application{Github: githubApp(t)}
	const installation = "installations/990013"
	for _, event := range [][2]string{{"installation_repositories", "added"}, {"installation", "suspend"}, {"installation", "new_permissions_accepted"}} {
		for range 2 {
			if _, err := app.Github.GetInstallationToken(context.Background(), "990013"); err != nil {
				t.Fatal(err)
			}
		}
		wantCalls(t, event[1], installation, "POST access_tokens")
		body := `{"action":"` + event[1] + `","installation":{"id":990013}}`
		req := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(body))
		req.Header.Set("X-GitHub-Event", event[0])
		req.Header.Set("X-Hub-Signature-256", signBody("whsec", body))
		rec := httptest.NewRecorder()
		app.GithubWebhook(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: status = %d", event[0], event[1], rec.Code)
		}
	}
}

func TestIntegrationPullRequestGithubCalls(t *testing.T) {
	ts := newTestServer(t)
	ts.app.Github = githubApp(t)
	conn := ts.connection(t)
	repo, installation := "me/calls-"+ts.suffix, fmt.Sprintf("installations/%d", ts.number)
	if _, err := ts.store.CreateGithubService(ts.user, ts.project.Id, "", "app", conn.Id, repo, ts.number, ".", "main", nil, 3000, true); err != nil {
		t.Fatal(err)
	}
	push := func(action, sha string) {
		t.Helper()
		ts.webhook(t, "pull_request", fmt.Sprintf(`{"action":%q,"number":7,"pull_request":{"head":{"ref":"feature","sha":%q,"repo":{"full_name":%q}}},"repository":{"id":%d,"full_name":%q},"installation":{"id":%d}}`, action, sha, repo, ts.number, repo, ts.number), http.StatusOK)
	}
	deployed := func(action, sha string) []string {
		t.Helper()
		push(action, sha)
		var preview store.GithubServicesTable
		eventually(t, sha+" is deployed", func() bool {
			services, err := ts.store.GetPreviewServicesByRepoPR(ts.number, 7)
			if err != nil || len(services) != 1 {
				return false
			}
			preview = services[0]
			return preview.CommitSHA == sha
		})
		if _, err := ts.store.UpdateGithubServiceStatusById(preview.Id, "running"); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the comment shows "+sha, func() bool {
			for _, body := range githubAPI.posted(repo) {
				if strings.Contains(body, "✅ `app` (`"+sha+"`)") {
					return true
				}
			}
			return false
		})
		calls := append(githubAPI.takeCalls(installation), githubAPI.takeCalls(repo)...)
		t.Logf("%s: %d calls: %q", action, len(calls), calls)
		return calls
	}

	token, find, post, patch := "POST access_tokens", "GET issues/7", "POST issues/7", "PATCH issues/comments"
	if got, want := deployed("opened", "sha1"), []string{token, find, post, patch, patch}; !reflect.DeepEqual(got, want) {
		t.Errorf("first push: calls = %q, want %q", got, want)
	}
	if got, want := deployed("synchronize", "sha2"), []string{patch, patch, patch}; !reflect.DeepEqual(got, want) {
		t.Errorf("second push: calls = %q, want %q", got, want)
	}

	refresh := func(sha string) {
		ts.app.refreshPreviewComment(context.Background(), pullRequest{Number: 7, RepoId: ts.number, Repo: repo, InstallationId: ts.number, HeadSHA: sha})
	}
	refresh("sha1")
	if got := githubAPI.posted(repo); len(got) != 1 || !strings.Contains(got[0], "`sha2`") || strings.Contains(got[0], "sha1") {
		t.Errorf("after an older deploy finished late: comments = %q, want sha2", got)
	}
	githubAPI.deleteComment(repo, 1)
	refresh("sha2")
	if got := githubAPI.posted(repo); len(got) != 2 || !strings.Contains(got[1], "`sha2`") {
		t.Errorf("after the comment was deleted: comments = %q, want a second one", got)
	}

	githubAPI.takeCalls(installation)
	ts.call(t, "GET", fmt.Sprintf("/github/installations/%d/repositories", ts.number), "", http.StatusOK, nil)
	wantCalls(t, "repository picker", installation, token)

	push("closed", "sha2")
	eventually(t, "the pull request is forgotten", func() bool { return !previewCommentTracked(ts.number, 7) })
	if got := githubAPI.posted(repo); len(got) != 2 || !strings.Contains(got[1], "torn down") {
		t.Errorf("after closing: comments = %q, want torn down", got)
	}
	refresh("sha2")
	if previewCommentTracked(ts.number, 7) {
		t.Error("a late deploy tracks the closed pull request again")
	}
	if got := githubAPI.posted(repo); !strings.Contains(got[1], "torn down") {
		t.Errorf("a late deploy replaced the comment with %q", got[1])
	}
}

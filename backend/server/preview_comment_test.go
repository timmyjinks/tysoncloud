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
	"testing"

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

func wantCalls(t *testing.T, what, repo string, want ...string) {
	t.Helper()
	if got := githubAPI.takeCalls(repo); !reflect.DeepEqual(got, want) {
		t.Errorf("%s: calls = %q, want %q", what, got, want)
	}
}

func TestIntegrationPreviewCommentIsWrittenWithoutLookups(t *testing.T) {
	ts := newTestServer(t)
	repoId, pr := ts.number, 7
	repo := "me/comment-writes-" + ts.suffix
	t.Cleanup(func() { _ = ts.store.DeletePreviewComment(repoId, pr) })
	app := &Application{Github: gh.NewService(config.Github{}, config.Registry{}), Store: ts.store}
	marker := previewMarker(repoId, pr)
	write := func(text string) {
		app.patchPreviewMainComment(context.Background(), "token", repo, repoId, pr, marker, marker+text)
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
	if id, err := ts.store.GetPreviewCommentID(repoId, pr); err != nil || id != 2 {
		t.Errorf("stored comment id = %d, %v, want 2", id, err)
	}

	restarted := &Application{Github: gh.NewService(config.Github{}, config.Registry{}), Store: ts.store}
	restarted.patchPreviewMainComment(context.Background(), "token", repo, repoId, pr, marker, marker+"five")
	wantCalls(t, "after a restart", repo, patch)

	app.markPreviewTornDown(context.Background(), "token", repoId, repo, pr)
	wantCalls(t, "tear-down", repo, patch)
	githubAPI.deleteComment(repo, 2)
	app.markPreviewTornDown(context.Background(), "token", repoId, repo, pr)
	wantCalls(t, "tear-down of a deleted comment", repo, patch, find)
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
	githubAPI.deleteComment(repo, 1)
	refresh("sha2")
	if got := githubAPI.posted(repo); len(got) != 2 || !strings.Contains(got[1], "`sha2`") {
		t.Errorf("after the comment was deleted: comments = %q, want a second one", got)
	}

	githubAPI.takeCalls(installation)
	ts.call(t, "GET", fmt.Sprintf("/github/installations/%d/repositories", ts.number), "", http.StatusOK, nil)
	wantCalls(t, "repository picker", installation, token)

	push("closed", "sha2")
	eventually(t, "the comment is forgotten", func() bool {
		id, err := ts.store.GetPreviewCommentID(ts.number, 7)
		return err == nil && id == 0
	})
	if got := githubAPI.posted(repo); len(got) != 2 || !strings.Contains(got[1], "torn down") {
		t.Errorf("after closing: comments = %q, want torn down", got)
	}
	refresh("sha2")
	if id, _ := ts.store.GetPreviewCommentID(ts.number, 7); id != 0 {
		t.Error("a late deploy saved the closed pull request's comment again")
	}
	if got := githubAPI.posted(repo); !strings.Contains(got[1], "torn down") {
		t.Errorf("a late deploy replaced the comment with %q", got[1])
	}
}

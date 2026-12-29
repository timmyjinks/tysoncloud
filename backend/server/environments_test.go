package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	authorizationv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	gatewayfake "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned/fake"

	"github.com/timmyjinks/tysoncloud/config"
	"github.com/timmyjinks/tysoncloud/deploy"
	gh "github.com/timmyjinks/tysoncloud/github"
	"github.com/timmyjinks/tysoncloud/kubernetes"
	"github.com/timmyjinks/tysoncloud/store"
)

func TestMain(m *testing.M) {
	http.DefaultClient.Transport = githubAPI
	// Set once: deploys in the background still read it after their test ends.
	statusPollInterval = 20 * time.Millisecond
	os.Exit(m.Run())
}

// githubAPI answers for api.github.com, so that no test talks to GitHub.
var githubAPI = &fakeGithubAPI{comments: map[string][]string{}, down: map[string]bool{}}

type fakeGithubAPI struct {
	mu       sync.Mutex
	comments map[string][]string // by repository, across pull requests
	down     map[string]bool
}

func (g *fakeGithubAPI) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "api.github.com" {
		return http.DefaultTransport.RoundTrip(r)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	reply := func(status int, body any) (*http.Response, error) {
		raw, _ := json.Marshal(body)
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(raw))), Request: r}, nil
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 {
		return reply(http.StatusNotFound, nil)
	}
	repo := parts[1] + "/" + parts[2]
	var in struct{ Body string }
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&in)
	}
	switch {
	case r.Method == http.MethodPost:
		g.comments[repo] = append(g.comments[repo], in.Body)
		return reply(http.StatusCreated, map[string]int{"id": len(g.comments[repo])})
	case r.Method == http.MethodPatch:
		var id int
		_, _ = fmt.Sscan(parts[len(parts)-1], &id)
		g.comments[repo][id-1] = in.Body
		return reply(http.StatusOK, nil)
	case strings.HasSuffix(r.URL.Path, "/comments"):
		if g.down[repo] {
			return reply(http.StatusBadGateway, nil)
		}
		out := []map[string]any{}
		for i, body := range g.comments[repo] {
			out = append(out, map[string]any{"id": i + 1, "body": body})
		}
		return reply(http.StatusOK, out)
	}
	return reply(http.StatusOK, map[string]any{"head": map[string]any{"sha": "headsha", "ref": "feature", "repo": map[string]string{"full_name": repo}}})
}

func (g *fakeGithubAPI) posted(repo string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.comments[repo])
}

func (g *fakeGithubAPI) setDown(repo string, down bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.down[repo] = down
}

type testServer struct {
	app     *Application
	store   *store.Store
	cs      *fake.Clientset
	dyn     *dynamicfake.FakeDynamicClient
	user    string
	suffix  string
	number  int64
	project store.ProjectsTable
	path    string
	router  http.Handler
	token   string

	mu     sync.Mutex
	builds []gh.BuildRequest
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	random := make([]byte, 6)
	_, _ = rand.Read(random)
	ts := &testServer{store: store.New(pool), suffix: hex.EncodeToString(random)}
	for _, b := range random {
		ts.number = ts.number<<8 | int64(b)
	}
	ts.user = "user_" + ts.suffix
	if ts.project, err = ts.store.CreateProject(ts.user, "env-"+ts.suffix); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ts.store.DeleteProject(ts.user, ts.project.Id) })
	ts.path = "/projects/" + ts.project.Id

	ts.cs = fake.NewClientset()
	ts.cs.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		review := action.(k8stesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview).DeepCopy()
		review.Status.Allowed = true
		return true, review, nil
	})
	ts.dyn = dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	ts.app = &Application{
		Store:  ts.store,
		Deploy: deploy.NewDeployService(kubernetes.NewKubernetesServiceWithClients("10.0.0.1", ts.cs, gatewayfake.NewClientset(), ts.dyn)),
		Github: gh.NewService(config.Github{InstallationToken: "test-token", WebhookSecret: "whsec"}, config.Registry{URL: "registry:5000"}),
		Config: config.Config{Server: config.Server{ClerkOAuthClientID: testOAuthClient, MaxProjects: 10}},
		build: func(_ context.Context, req gh.BuildRequest) (gh.Build, error) {
			ts.mu.Lock()
			defer ts.mu.Unlock()
			ts.builds = append(ts.builds, req)
			commit := req.Commit
			if commit == "" {
				commit = "tip-of-" + req.Branch
			}
			return gh.Build{Image: req.ImageTag, Commit: commit}, nil
		},
	}
	production, err := ts.store.GetProductionEnvironment(ts.project.Id)
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.app.Deploy.CreateProject(context.Background(), production.Namespace); err != nil {
		t.Fatal(err)
	}
	ts.router = Mount(ts.app)
	ts.token = newFakeClerk(t).token(t, "at+jwt", jwt.MapClaims{"client_id": testOAuthClient, "sub": ts.user})
	return ts
}

// call sends a request as the test's user, checks the status and decodes the
// response into out unless it is nil.
func (ts *testServer) call(t *testing.T, method, path, body string, want int, out any) string {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+ts.token)
	rec := httptest.NewRecorder()
	ts.router.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("%s %s: status = %d, want %d: %s", method, path, rec.Code, want, rec.Body)
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Body.String()
}

func (ts *testServer) webhook(t *testing.T, event, body string, want int) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(body))
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-Hub-Signature-256", signBody("whsec", body))
	rec := httptest.NewRecorder()
	ts.router.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("%s webhook: status = %d, want %d: %s", event, rec.Code, want, rec.Body)
	}
}

func (ts *testServer) connection(t *testing.T) store.GithubConnectionsTable {
	t.Helper()
	if err := ts.store.CreateGithubConnection(ts.user, ts.number); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ts.store.DeleteGithubConnectionByInstallationId(fmt.Sprint(ts.number)) })
	conn, err := ts.store.GetGithubConnection(ts.user)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func (ts *testServer) production(t *testing.T) store.EnvironmentsTable {
	t.Helper()
	env, err := ts.store.GetProductionEnvironment(ts.project.Id)
	if err != nil {
		t.Fatal(err)
	}
	return env
}

// image is what a service was last deployed with, or "" if it wasn't.
func (ts *testServer) image(t *testing.T, namespace, name string) string {
	t.Helper()
	image, err := ts.app.Deploy.DeployedImage(context.Background(), deploy.Service{Namespace: namespace, Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return image
}

func (ts *testServer) env(t *testing.T, namespace, name string) map[string]string {
	t.Helper()
	env, err := ts.app.Deploy.GetServiceEnv(context.Background(), deploy.Service{Namespace: namespace, Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func (ts *testServer) hasNamespace(t *testing.T, name string) bool {
	t.Helper()
	_, err := ts.cs.CoreV1().Namespaces().Get(context.Background(), name, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	return err == nil
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func byName[T any](items []T, name func(T) string) map[string]T {
	out := map[string]T{}
	for _, item := range items {
		out[name(item)] = item
	}
	return out
}

func (ts *testServer) resources(t *testing.T, environmentId string) map[string]store.EnvironmentResource {
	t.Helper()
	list, err := ts.store.GetEnvironmentResources(environmentId)
	if err != nil {
		t.Fatal(err)
	}
	return byName(list, func(r store.EnvironmentResource) string { return r.Name })
}

func TestIntegrationCreateProjectMakesProductionNamespace(t *testing.T) {
	ts := newTestServer(t)
	ts.call(t, "POST", "/projects", `{"name":"new-`+ts.suffix+`"}`, http.StatusCreated, nil)
	projects, err := ts.store.GetProjects(ts.user)
	if err != nil {
		t.Fatal(err)
	}
	project, ok := byName(projects, func(p store.ProjectsTable) string { return p.Name })["new-"+ts.suffix]
	if !ok {
		t.Fatalf("projects = %+v, want new-%s", projects, ts.suffix)
	}
	t.Cleanup(func() { _ = ts.store.DeleteProject(ts.user, project.Id) })
	production, err := ts.store.GetProductionEnvironment(project.Id)
	if err != nil {
		t.Fatal(err)
	}
	if production.Namespace != "proj-"+project.Id || !ts.hasNamespace(t, production.Namespace) {
		t.Errorf("production = %+v, want an existing namespace proj-%s", production, project.Id)
	}
}

func TestIntegrationDeleteProjectRemovesEveryNamespace(t *testing.T) {
	ts := newTestServer(t)
	ts.call(t, "POST", ts.path+"/services", `{"name":"web","image":"nginx","port":80}`, http.StatusCreated, nil)
	ts.app.deployProjectPreview(ts.project.Id, nil, pullRequest{Number: 7})
	envs, err := ts.store.GetEnvironments(ts.project.Id)
	if err != nil || len(envs) != 2 {
		t.Fatalf("environments = %v, %v; want two", envs, err)
	}
	for _, env := range envs {
		if !ts.hasNamespace(t, env.Namespace) {
			t.Fatalf("%s has no namespace", env.Name)
		}
	}
	ts.call(t, "DELETE", ts.path, "", http.StatusNoContent, nil)
	for _, env := range envs {
		if ts.hasNamespace(t, env.Namespace) {
			t.Errorf("the namespace of %s was left behind", env.Name)
		}
	}
}

func TestIntegrationPullRequestPreview(t *testing.T) {
	ts := newTestServer(t)
	conn := ts.connection(t)
	repo, sibling := "me/app-"+ts.suffix, "me/worker-"+ts.suffix
	app, err := ts.store.CreateGithubService(ts.user, ts.project.Id, "", "app", conn.Id, repo, ts.number, ".", "main", nil, 3000, true)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := ts.store.CreateGithubService(ts.user, ts.project.Id, "", "worker", conn.Id, sibling, ts.number+1, ".", "main", nil, 3001, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.app.deployGithubService(context.Background(), worker, githubBuild{InstallationId: ts.number, Branch: "main", Tag: "abc", Env: map[string][]byte{"KEY": []byte("value")}}); err != nil {
		t.Fatal(err)
	}
	ts.call(t, "POST", ts.path+"/services", `{"name":"cache","image":"redis:8","port":6379,"env":"MODE=prod"}`, http.StatusCreated, nil)

	event := func(action string) string {
		return fmt.Sprintf(`{"action":%q,"number":7,"pull_request":{"head":{"ref":"feature","sha":"headsha","repo":{"full_name":%q}}},"repository":{"id":%d,"full_name":%q},"installation":{"id":%d}}`, action, repo, ts.number, repo, ts.number)
	}
	// A failed lookup must not turn into a second comment.
	githubAPI.setDown(repo, true)
	ts.webhook(t, "pull_request", event("opened"), http.StatusOK)
	ts.webhook(t, "pull_request", event("synchronize"), http.StatusOK)
	var preview store.EnvironmentsTable
	commits := func() (string, string) {
		envs, err := ts.store.GetEnvironments(ts.project.Id)
		if err != nil || len(envs) != 2 {
			return "", ""
		}
		preview = envs[1]
		list, _ := ts.store.GetGithubServices(preview.Id)
		services := byName(list, func(g store.GithubServicesTable) string { return g.Name })
		return services["app"].CommitSHA, services["worker"].CommitSHA
	}
	eventually(t, "both GitHub services are in the preview", func() bool {
		a, b := commits()
		return a == "headsha" && b == "tip-of-main"
	})
	if got := githubAPI.posted(repo); len(got) != 0 {
		t.Errorf("posted %d comments while GitHub couldn't be read", len(got))
	}

	copies := ts.resources(t, preview.Id)
	if len(copies) != 3 {
		t.Fatalf("preview = %v, want app, worker and cache", copies)
	}
	if got, want := ts.image(t, preview.Namespace, copies["worker"].ResourceName), "registry:5000/"+worker.ResourceName+":abc"; got != want {
		t.Errorf("service from another repository runs %q, want production's %q", got, want)
	}
	if got := ts.env(t, preview.Namespace, copies["worker"].ResourceName)["KEY"]; got != "value" {
		t.Errorf("copied variable = %q", got)
	}
	if got := ts.image(t, preview.Namespace, copies["app"].ResourceName); !strings.Contains(got, "/"+app.ResourceName+":pr-7-headsha") {
		t.Errorf("service from the pull request runs %q", got)
	}

	githubAPI.setDown(repo, false)
	ts.webhook(t, "pull_request", event("synchronize"), http.StatusOK)
	eventually(t, "the comment is posted", func() bool { return len(githubAPI.posted(repo)) > 0 })

	// A push deploys to production, never to the preview.
	before := ts.image(t, preview.Namespace, copies["app"].ResourceName)
	ts.webhook(t, "push", fmt.Sprintf(`{"ref":"refs/heads/main","after":"0123456789abcdef","repository":{"id":%d,"full_name":%q},"installation":{"id":%d}}`, ts.number, repo, ts.number), http.StatusAccepted)
	eventually(t, "the push is deployed", func() bool {
		g, err := ts.store.GetGithubServiceById(app.Id)
		return err == nil && g.CommitSHA == "tip-of-main"
	})
	if got := ts.image(t, app.Namespace, app.ResourceName); !strings.HasSuffix(got, ":0123456789ab") {
		t.Errorf("production runs %q after the push", got)
	}
	if got := ts.image(t, preview.Namespace, copies["app"].ResourceName); got != before {
		t.Errorf("the push changed the preview to %q", got)
	}

	// Editing the variables keeps the pushed image instead of an older "latest".
	ts.call(t, "PUT", ts.path+"/github_services/"+app.Id, `{"name":"app","port":3000,"env":"A=1"}`, http.StatusOK, nil)
	if got := ts.image(t, app.Namespace, app.ResourceName); !strings.HasSuffix(got, ":0123456789ab") {
		t.Errorf("production runs %q after an edit", got)
	}

	ts.webhook(t, "pull_request", event("closed"), http.StatusOK)
	eventually(t, "the preview is gone", func() bool {
		_, err := ts.store.GetEnvironment(ts.project.Id, preview.Id)
		return err != nil && !ts.hasNamespace(t, preview.Namespace)
	})
	eventually(t, "the comment says so", func() bool {
		got := githubAPI.posted(repo)
		return len(got) > 0 && strings.Contains(got[0], "torn down")
	})
	// A deploy that was still running when the pull request closed.
	ts.app.refreshPreviewComment(context.Background(), pullRequest{Number: 7, RepoId: ts.number, Repo: repo, InstallationId: ts.number})
	if got := githubAPI.posted(repo); !strings.Contains(got[0], "torn down") {
		t.Errorf("a late deploy replaced the comment with %q", got[0])
	}
	if got := githubAPI.posted(repo); len(got) != 1 {
		t.Errorf("posted %d comments, want one", len(got))
	}
	if prod := ts.resources(t, ts.production(t).Id); len(prod) != 3 {
		t.Errorf("production = %v, want its three services", prod)
	}
}

func TestIntegrationBuildAfterDelete(t *testing.T) {
	ts := newTestServer(t)
	conn := ts.connection(t)
	svc, err := ts.store.CreateGithubService(ts.user, ts.project.Id, "", "app", conn.Id, "me/app", ts.number, ".", "main", nil, 3000, true)
	if err != nil {
		t.Fatal(err)
	}
	ts.app.build = func(context.Context, gh.BuildRequest) (gh.Build, error) {
		return gh.Build{Image: "app:1"}, ts.store.DeleteGithubService(svc.Id, ts.user)
	}
	if err := ts.app.deployGithubService(context.Background(), svc, githubBuild{InstallationId: ts.number}); err == nil {
		t.Error("deployed a service that was deleted during its build")
	}
	if got := ts.image(t, svc.Namespace, svc.ResourceName); got != "" {
		t.Errorf("deployed %q", got)
	}

	failing, err := ts.store.CreateGithubService(ts.user, ts.project.Id, "", "broken", conn.Id, "me/app", ts.number, ".", "main", nil, 3000, true)
	if err != nil {
		t.Fatal(err)
	}
	ts.app.build = func(context.Context, gh.BuildRequest) (gh.Build, error) { return gh.Build{}, errors.New("no") }
	_ = ts.app.deployGithubService(context.Background(), failing, githubBuild{InstallationId: ts.number})
	if g, err := ts.store.GetGithubServiceById(failing.Id); err != nil || g.Status != "failed" || g.CommitSHA != "" {
		t.Errorf("after a failed build = %+v, %v", g, err)
	}
}

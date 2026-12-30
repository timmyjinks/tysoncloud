package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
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
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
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
	credentialsPoll = 10 * time.Millisecond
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
	ts.dyn = dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "postgresql.cnpg.io", Version: "v1", Resource: "clusters"}: "ClusterList",
	})
	// Stands in for CNPG, which writes each database's credentials to a Secret.
	ts.dyn.PrependReactor("patch", "clusters", func(action k8stesting.Action) (bool, runtime.Object, error) {
		patch := action.(k8stesting.PatchAction)
		_, err := ts.cs.CoreV1().Secrets(patch.GetNamespace()).Create(context.Background(), &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: patch.GetName() + "-app"},
			Data:       map[string][]byte{"password": []byte("password-of-" + patch.GetName())},
		}, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			err = nil
		}
		return true, &unstructured.Unstructured{Object: map[string]any{}}, err
	})
	ts.app = &Application{
		Store:  ts.store,
		Deploy: deploy.NewDeployService(kubernetes.NewKubernetesServiceWithClients("10.0.0.1", ts.cs, gatewayfake.NewClientset(), ts.dyn)),
		Github: gh.NewService(config.Github{InstallationToken: "test-token", WebhookSecret: "whsec"}, config.Registry{URL: "registry:5000"}),
		Config: config.Config{Server: config.Server{ClerkOAuthClientID: testOAuthClient, MaxProjects: 10, MaxEnvironments: 3}},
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

// create makes an environment through the API and returns it.
func (ts *testServer) create(t *testing.T, body string) store.EnvironmentsTable {
	t.Helper()
	var created EnvironmentResponse
	ts.call(t, "POST", ts.path+"/environments", body, http.StatusCreated, &created)
	env, err := ts.store.GetEnvironment(ts.project.Id, created.Id)
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestIntegrationEnvironmentsAPI(t *testing.T) {
	ts := newTestServer(t)
	prod := ts.production(t)
	if body := ts.call(t, "GET", "/features", "", http.StatusOK, nil); !strings.Contains(body, `"environments":true`) {
		t.Errorf("features = %s", body)
	}

	ts.call(t, "POST", ts.path+"/services", `{"name":"web","image":"nginx:1","port":80}`, http.StatusCreated, nil)
	staging := ts.create(t, `{"name":"staging"}`)
	if staging.Namespace != "proj-"+staging.Id || !ts.hasNamespace(t, staging.Namespace) {
		t.Errorf("staging = %+v, want its own namespace", staging)
	}
	ts.call(t, "POST", ts.path+"/services", `{"name":"web","image":"nginx:2","port":80,"environment_id":"`+staging.Id+`"}`, http.StatusCreated, nil)
	ts.call(t, "POST", ts.path+"/databases", `{"name":"main","engine":"postgres","environment_id":"`+staging.Id+`"}`, http.StatusCreated, nil)
	config, _ := json.Marshal(map[string]string{"environment_id": staging.Id, "content": "[[services]]\nname = \"queue\"\nimage = \"redis\"\nport = 6379\n"})
	ts.call(t, "POST", ts.path+"/config", string(config), http.StatusCreated, nil)

	names := func(query string) string {
		t.Helper()
		var services []ServiceResponse
		ts.call(t, "GET", ts.path+"/services"+query, "", http.StatusOK, &services)
		out := []string{}
		for _, svc := range services {
			out = append(out, svc.Name+"="+svc.Image)
			if want := map[bool]string{true: prod.Id, false: staging.Id}[query == ""]; svc.EnvironmentId != want {
				t.Errorf("%s has environment %s, want %s", svc.Name, svc.EnvironmentId, want)
			}
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	if got := names(""); got != "web=nginx:1" {
		t.Errorf("services without an environment = %q, want only production's", got)
	}
	if got := names("?environment=" + staging.Id); got != "queue=redis web=nginx:2" {
		t.Errorf("services in staging = %q", got)
	}
	var databases []DatabaseResponse
	if ts.call(t, "GET", ts.path+"/databases", "", http.StatusOK, &databases); len(databases) != 0 {
		t.Errorf("databases without an environment = %v", databases)
	}
	if web := ts.resources(t, staging.Id)["web"]; ts.image(t, staging.Namespace, web.ResourceName) != "nginx:2" {
		t.Error("staging's web isn't running in staging's namespace")
	}

	var envs []EnvironmentResponse
	ts.call(t, "GET", ts.path+"/environments", "", http.StatusOK, &envs)
	if len(envs) != 2 || envs[0].Name != "production" || envs[0].Resources != 1 || envs[1].Name != "staging" || envs[1].Resources != 3 {
		t.Errorf("environments = %+v", envs)
	}

	one := ts.path + "/environments/"
	for _, name := range []string{"production", "pr-7", "Staging", "-a", "a_b", "", strings.Repeat("a", 33)} {
		ts.call(t, "PUT", one+staging.Id, `{"name":"`+name+`"}`, http.StatusBadRequest, nil)
	}
	ts.call(t, "POST", ts.path+"/environments", `{"name":"production"}`, http.StatusBadRequest, nil)
	ts.call(t, "PUT", one+prod.Id, `{"name":"live"}`, http.StatusBadRequest, nil)
	ts.call(t, "DELETE", one+prod.Id, "", http.StatusBadRequest, nil)
	var renamed EnvironmentResponse
	if ts.call(t, "PUT", one+staging.Id, `{"name":"qa"}`, http.StatusOK, &renamed); renamed.Name != "qa" || renamed.Namespace != staging.Namespace || renamed.Resources != 3 {
		t.Errorf("renamed = %+v", renamed)
	}

	ts.create(t, `{"name":"two"}`)
	ts.call(t, "PUT", one+staging.Id, `{"name":"two"}`, http.StatusConflict, nil)
	ts.create(t, `{"name":"three"}`)
	ts.call(t, "POST", ts.path+"/environments", `{"name":"four"}`, http.StatusForbidden, nil)

	ts.call(t, "DELETE", one+staging.Id, "", http.StatusNoContent, nil)
	ts.call(t, "GET", one+staging.Id, "", http.StatusNotFound, nil)
	if ts.hasNamespace(t, staging.Namespace) || !ts.hasNamespace(t, prod.Namespace) {
		t.Error("deleting staging should delete its namespace and only that")
	}
}

func TestIntegrationOtherProjectsEnvironmentIsRefused(t *testing.T) {
	ts := newTestServer(t)
	other, err := ts.store.CreateProject(ts.user, "other-"+ts.suffix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ts.store.DeleteProject(ts.user, other.Id) })
	foreign, err := ts.store.CreateEnvironment(other.Id, "staging")
	if err != nil {
		t.Fatal(err)
	}
	id := `"environment_id":"` + foreign.Id + `"`
	for _, tt := range []struct{ method, path, body string }{
		{"GET", "/environments/" + foreign.Id, ""},
		{"PUT", "/environments/" + foreign.Id, `{"name":"mine"}`},
		{"DELETE", "/environments/" + foreign.Id, ""},
		{"GET", "/environments/not-an-id", ""},
		{"POST", "/environments", `{"name":"copy","copy_from":"` + foreign.Id + `"}`},
		{"GET", "/services?environment=" + foreign.Id, ""},
		{"GET", "/github_services?environment=" + foreign.Id, ""},
		{"GET", "/databases?environment=" + foreign.Id, ""},
		{"POST", "/services", `{"name":"web","image":"nginx","port":80,` + id + `}`},
		{"POST", "/github_services", `{"name":"web","repo":"me/app","repo_id":1,"port":80,` + id + `}`},
		{"POST", "/databases", `{"name":"main","engine":"postgres",` + id + `}`},
		{"POST", "/config", `{"content":"",` + id + `}`},
		{"PUT", "", `{"preview_base_environment_id":"` + foreign.Id + `"}`},
	} {
		ts.call(t, tt.method, ts.path+tt.path, tt.body, http.StatusNotFound, nil)
	}
	if left, err := ts.store.GetEnvironments(other.Id); err != nil || len(left) != 2 {
		t.Errorf("the other project's environments = %v, %v", left, err)
	}
	if envs, err := ts.store.GetEnvironments(ts.project.Id); err != nil || len(envs) != 1 {
		t.Errorf("environments = %v, %v; want only production", envs, err)
	}
}

// productionStack is a project with a service that uses the others: by private
// domain, public domain, and a database with its password.
func (ts *testServer) productionStack(t *testing.T) (api, app, main store.EnvironmentResource) {
	t.Helper()
	conn := ts.connection(t)
	ts.call(t, "POST", ts.path+"/databases", `{"name":"main","engine":"postgres","storage_gb":4}`, http.StatusCreated, nil)
	ts.call(t, "POST", ts.path+"/services", `{"name":"api","image":"api:1","port":8080,"domain":"api-`+ts.suffix+`"}`, http.StatusCreated, nil)
	g, err := ts.store.CreateGithubService(ts.user, ts.project.Id, "", "app", conn.Id, "me/app-"+ts.suffix, ts.number, ".", "main", nil, 3000, true)
	if err != nil {
		t.Fatal(err)
	}
	prod := ts.resources(t, ts.production(t).Id)
	api, main = prod["api"], prod["main"]
	env := fmt.Sprintf("DATABASE_URL=postgresql://app:password-of-%s@%s:5432/app\nAPP=http://svc-%s\nSELF=https://%s\nSTRIPE_KEY=sk_live_1", main.ResourceName, main.PrivateDomain, g.Id, api.PublicDomain)
	body, _ := json.Marshal(map[string]any{"name": "api", "image": "api:1", "port": 8080, "domain": "api-" + ts.suffix, "env": env})
	ts.call(t, "PUT", ts.path+"/services/"+api.Id, string(body), http.StatusOK, nil)
	ts.call(t, "POST", ts.path+"/services/"+api.Id+"/volumes", `{"mount_path":"/data","storage_gb":3}`, http.StatusCreated, nil)
	if err := ts.app.deployGithubService(context.Background(), g, githubBuild{InstallationId: ts.number, Branch: "main", Env: map[string][]byte{"API": []byte("http://" + api.PrivateDomain)}}); err != nil {
		t.Fatal(err)
	}
	return api, g.Resource(), main
}

// checkNoProduction fails if a variable in an environment still points at
// production.
func (ts *testServer) checkNoProduction(t *testing.T, env store.EnvironmentsTable, production ...store.EnvironmentResource) {
	t.Helper()
	for name, res := range ts.resources(t, env.Id) {
		if res.Type == "database" {
			continue
		}
		for key, value := range ts.env(t, res.Namespace, res.ResourceName) {
			for _, p := range production {
				for _, secret := range []string{p.Id, p.Namespace, p.PublicDomain, "password-of-" + p.ResourceName} {
					if secret != "" && strings.Contains(value, secret) {
						t.Errorf("%s of %s in %s still has production's %s: %s", key, name, env.Name, secret, value)
					}
				}
			}
		}
	}
}

func TestIntegrationCopyEnvironment(t *testing.T) {
	ts := newTestServer(t)
	api, app, main := ts.productionStack(t)

	ts.call(t, "POST", ts.path+"/environments", `{"name":"staging","copy_from":"`+api.EnvironmentId+`","branches":{"`+api.Id+`":"dev"}}`, http.StatusBadRequest, nil)
	staging := ts.create(t, `{"name":"staging","copy_from":"`+api.EnvironmentId+`","branches":{"`+app.Id+`":"develop"}}`)
	copies := ts.resources(t, staging.Id)
	if len(copies) != 3 {
		t.Fatalf("staging = %v, want api, app and main", copies)
	}
	eventually(t, "the copies are deployed", func() bool {
		g, err := ts.store.GetGithubServiceById(copies["app"].Id)
		return err == nil && g.CommitSHA == "tip-of-develop" && ts.image(t, staging.Namespace, copies["api"].ResourceName) == "api:1"
	})
	ts.checkNoProduction(t, staging, api, app, main)
	env := ts.env(t, staging.Namespace, copies["api"].ResourceName)
	want := map[string]string{
		"DATABASE_URL": fmt.Sprintf("postgresql://app:password-of-%s@%s:5432/app", copies["main"].ResourceName, copies["main"].PrivateDomain),
		"APP":          "http://svc-" + copies["app"].Id,
		"SELF":         "https://" + copies["api"].PublicDomain,
		"STRIPE_KEY":   "sk_live_1",
	}
	if !maps.Equal(env, want) {
		t.Errorf("staging's variables = %v, want %v", env, want)
	}
	if got := ts.env(t, api.Namespace, api.ResourceName)["DATABASE_URL"]; !strings.Contains(got, main.PrivateDomain) {
		t.Errorf("production's variables changed: %s", got)
	}
	eventually(t, "the volume is copied", func() bool {
		volume, err := ts.store.GetVolume(copies["api"].Id)
		return err == nil && volume.MountPath == "/data" && volume.StorageGB == 3
	})
	if ts.mu.Lock(); ts.builds[len(ts.builds)-1].Branch != "develop" || string(ts.builds[len(ts.builds)-1].Env["API"]) != "http://"+copies["api"].PrivateDomain {
		t.Errorf("last build = %+v, want develop with staging's variables", ts.builds[len(ts.builds)-1])
	}
	ts.mu.Unlock()
}

func TestIntegrationPreviewVariablesAndEdits(t *testing.T) {
	ts := newTestServer(t)
	api, app, main := ts.productionStack(t)
	g, err := ts.store.GetGithubServiceById(app.Id)
	if err != nil {
		t.Fatal(err)
	}
	// Staging has the same repository, but previews only copy one environment.
	if _, err := ts.store.CreateGithubService(ts.user, ts.project.Id, ts.create(t, `{"name":"staging"}`).Id, "app", g.GithubConnectionId, g.RepoName, g.RepoId, ".", "main", nil, 3000, true); err != nil {
		t.Fatal(err)
	}
	open := fmt.Sprintf(`{"action":"opened","number":7,"pull_request":{"head":{"ref":"feature","sha":"headsha","repo":{"full_name":%q}}},"repository":{"id":%d,"full_name":%q},"installation":{"id":%d}}`, g.RepoName, ts.number, g.RepoName, ts.number)
	ts.webhook(t, "pull_request", open, http.StatusOK)
	var preview store.EnvironmentsTable
	eventually(t, "the preview is deployed", func() bool {
		envs, err := ts.store.GetEnvironments(ts.project.Id)
		if err != nil || len(envs) < 3 {
			return false
		}
		preview = envs[2]
		list, err := ts.store.GetGithubServices(preview.Id)
		res := ts.resources(t, preview.Id)
		return err == nil && len(list) == 1 && list[0].CommitSHA == "headsha" && ts.image(t, preview.Namespace, res["api"].ResourceName) != ""
	})
	if envs, _ := ts.store.GetEnvironments(ts.project.Id); len(envs) != 3 {
		t.Errorf("environments = %v, want production, staging and one preview", envs)
	}
	ts.checkNoProduction(t, preview, api, app, main)
	copies := ts.resources(t, preview.Id)

	// Previews from before variables were rewritten still have the old values.
	stale := copies["api"]
	if err := ts.app.Deploy.CreateService(context.Background(), deploy.Service{Namespace: stale.Namespace, Name: stale.ResourceName, Image: "api:1", Port: 8080, Hostname: stale.PublicDomain, Env: map[string][]byte{"DATABASE_URL": []byte("postgresql://app:password-of-" + main.ResourceName + "@" + main.PrivateDomain), "EDITED": []byte("yes")}}, ts.app.serviceVisibility(stale.Id)); err != nil {
		t.Fatal(err)
	}
	ts.app.deployProjectPreview(ts.project.Id, nil, pullRequest{Number: 7, RepoId: ts.number})
	ts.checkNoProduction(t, preview, api, app, main)
	if env := ts.env(t, stale.Namespace, stale.ResourceName); env["EDITED"] != "yes" || env["PREVIEW_URL"] != "https://"+stale.PublicDomain {
		t.Errorf("variables after a new commit = %v, want the edit kept", env)
	}

	edit := ts.path + "/services/" + stale.Id
	ts.call(t, "PUT", edit, `{"name":"renamed","image":"api:1","port":8080}`, http.StatusBadRequest, nil)
	ts.call(t, "PUT", edit, `{"name":"api","image":"api:2","port":8080}`, http.StatusBadRequest, nil)
	ts.call(t, "PUT", edit, `{"name":"api","image":"api:1","port":8080,"domain":"mine"}`, http.StatusBadRequest, nil)
	ts.call(t, "PUT", edit, `{"name":"api","image":"api:1","port":8080,"public":false}`, http.StatusBadRequest, nil)
	ts.call(t, "PUT", edit, `{"name":"api","image":"api:1","port":9090,"env":"A=1","domain":"`+stale.PublicDomain+`"}`, http.StatusOK, nil)
	if env, now := ts.env(t, stale.Namespace, stale.ResourceName), ts.resources(t, preview.Id)["api"]; now.Port != 9090 || env["A"] != "1" || env["PREVIEW_URL"] == "" || env["EDITED"] != "" {
		t.Errorf("after an edit: port = %d, variables = %v", now.Port, env)
	}
	var edited GithubServiceResponse
	ts.call(t, "PUT", ts.path+"/github_services/"+copies["app"].Id, `{"name":"app","port":3001,"env":"B=2"}`, http.StatusOK, &edited)
	if got := ts.image(t, preview.Namespace, copies["app"].ResourceName); edited.Port != 3001 || !strings.HasSuffix(got, ":pr-7-headsha") {
		t.Errorf("after an edit: %+v running %s", edited, got)
	}

	in := `"environment_id":"` + preview.Id + `"`
	ts.call(t, "POST", ts.path+"/services", `{"name":"new","image":"nginx","port":80,`+in+`}`, http.StatusBadRequest, nil)
	ts.call(t, "POST", ts.path+"/databases", `{"name":"new","engine":"postgres",`+in+`}`, http.StatusBadRequest, nil)
	ts.call(t, "POST", ts.path+"/config", `{"content":"",`+in+`}`, http.StatusBadRequest, nil)
	ts.call(t, "POST", ts.path+"/services/"+stale.Id+"/volumes", `{"mount_path":"/data","storage_gb":1}`, http.StatusBadRequest, nil)
	ts.call(t, "PUT", ts.path+"/databases/"+copies["main"].Id, `{"name":"main","engine":"postgres","storage_gb":9}`, http.StatusBadRequest, nil)
	ts.call(t, "POST", ts.path+"/github_services/"+copies["app"].Id+"/redeploy", "", http.StatusBadRequest, nil)
	ts.call(t, "POST", ts.path+"/environments", `{"name":"x","copy_from":"`+preview.Id+`"}`, http.StatusBadRequest, nil)
	ts.call(t, "PUT", ts.path+"/environments/"+preview.Id, `{"name":"x"}`, http.StatusBadRequest, nil)
	ts.call(t, "PUT", ts.path, `{"preview_base_environment_id":"`+preview.Id+`"}`, http.StatusBadRequest, nil)
	ts.call(t, "DELETE", ts.path+"/environments/"+preview.Id, "", http.StatusNoContent, nil)
}

func TestIntegrationPreviewBase(t *testing.T) {
	ts := newTestServer(t)
	staging := ts.create(t, `{"name":"staging"}`)
	ts.call(t, "POST", ts.path+"/services", `{"name":"live","image":"nginx","port":80}`, http.StatusCreated, nil)
	ts.call(t, "POST", ts.path+"/services", `{"name":"test","image":"nginx","port":80,"environment_id":"`+staging.Id+`"}`, http.StatusCreated, nil)
	copied := func(pr int) string {
		t.Helper()
		ts.app.deployProjectPreview(ts.project.Id, nil, pullRequest{Number: pr})
		env, err := ts.store.EnsurePreviewEnvironment(ts.project.Id, pr)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(slices.Collect(maps.Keys(ts.resources(t, env.Id))), " ")
	}
	base := func() string {
		t.Helper()
		var project ProjectResponse
		ts.call(t, "GET", ts.path, "", http.StatusOK, &project)
		return project.PreviewBaseEnvironmentId
	}
	if got := copied(1); got != "live" || base() != "" {
		t.Errorf("default preview = %q from %q, want production", got, base())
	}
	ts.call(t, "PUT", ts.path, `{"preview_base_environment_id":"`+staging.Id+`"}`, http.StatusOK, nil)
	if got := copied(2); got != "test" || base() != staging.Id {
		t.Errorf("preview = %q from %q, want staging", got, base())
	}
	ts.call(t, "PUT", ts.path, `{"preview_base_environment_id":"`+ts.production(t).Id+`"}`, http.StatusOK, nil)
	if base() != "" {
		t.Errorf("base = %q, want production", base())
	}
	ts.call(t, "PUT", ts.path, `{}`, http.StatusBadRequest, nil)
}

func TestNewReplacer(t *testing.T) {
	r := newReplacer(map[string]string{"svc-a": "svc-x", "svc-a-pr-7": "svc-y", "": "never", "secret": "other"})
	if got := r.Replace("svc-a-pr-7 svc-a secret"); got != "svc-y svc-x other" {
		t.Errorf("replaced = %q", got)
	}
}

func TestIntegrationPromotion(t *testing.T) {
	ts := newTestServer(t)
	api, app, main := ts.productionStack(t)
	ts.call(t, "POST", ts.path+"/services", `{"name":"legacy","image":"old","port":80}`, http.StatusCreated, nil)
	staging := ts.create(t, `{"name":"staging","copy_from":"`+api.EnvironmentId+`","branches":{"`+app.Id+`":"develop"}}`)
	copies := ts.resources(t, staging.Id)
	eventually(t, "staging is deployed", func() bool {
		g, err := ts.store.GetGithubServiceById(copies["app"].Id)
		return err == nil && g.CommitSHA == "tip-of-develop" && g.Status != "building" && g.Status != "deploying" &&
			ts.image(t, staging.Namespace, copies["api"].ResourceName) != "" && ts.image(t, staging.Namespace, copies["legacy"].ResourceName) != ""
	})

	in := `,"environment_id":"` + staging.Id + `"}`
	ts.call(t, "DELETE", ts.path+"/services/"+copies["legacy"].Id, "", http.StatusNoContent, nil)
	ts.call(t, "POST", ts.path+"/databases", `{"name":"cache","engine":"postgres"`+in, http.StatusCreated, nil)
	cache := ts.resources(t, staging.Id)["cache"]
	body, _ := json.Marshal(map[string]any{"name": "worker", "image": "worker:1", "port": 9000, "environment_id": staging.Id,
		"env": "CACHE=postgresql://app:password-of-" + cache.ResourceName + "@" + cache.PrivateDomain + "/app\nMAIN=" + copies["main"].PrivateDomain + "\nMODE=fast"})
	ts.call(t, "POST", ts.path+"/services", string(body), http.StatusCreated, nil)
	ts.call(t, "PUT", ts.path+"/services/"+copies["api"].Id, `{"name":"api","image":"api:2","port":8081,"env":"STRIPE_KEY=sk_test\nNEW_KEY=secret-value"}`, http.StatusOK, nil)

	path := ts.path + "/environments/" + staging.Id + "/promotion"
	review := func() (PromotionResponse, map[string]PromotionItem) {
		t.Helper()
		var plan PromotionResponse
		body := ts.call(t, "GET", path, "", http.StatusOK, &plan)
		if strings.Contains(body, "secret-value") || strings.Contains(body, "password-of-") {
			t.Errorf("the review has a variable's value: %s", body)
		}
		items := map[string]PromotionItem{}
		for _, item := range plan.Items {
			items[item.Name] = item
		}
		return plan, items
	}
	promote := func(status int, fingerprint string, items ...string) string {
		t.Helper()
		ts.router = Mount(ts.app) // starts with an unused build limit
		body, _ := json.Marshal(PromotionRequest{Fingerprint: fingerprint, Items: items})
		return ts.call(t, "POST", path, string(body), status, nil)
	}
	plan, items := review()
	for name, want := range map[string]string{"api": promoteUpdate, "app": promoteUpdate, "main": promoteUnchanged, "cache": promoteCreate, "worker": promoteCreate, "legacy": promoteMissing} {
		if items[name].Action != want {
			t.Errorf("%s = %+v, want %s", name, items[name], want)
		}
	}
	if got := items["api"]; !slices.Equal(got.MissingEnv, []string{"NEW_KEY"}) || !slices.Equal(got.Changes, []PromotionChange{{"image", "api:1", "api:2"}, {"port", "8080", "8081"}}) {
		t.Errorf("api = %+v", got)
	}
	if got := items["worker"].Requires; !slices.Equal(got, []string{"database:cache"}) {
		t.Errorf("worker requires %v, want only the database that production doesn't have", got)
	}

	promote(http.StatusConflict, "old", "service:api")
	promote(http.StatusBadRequest, plan.Fingerprint)
	promote(http.StatusBadRequest, plan.Fingerprint, "service:legacy")
	promote(http.StatusBadRequest, plan.Fingerprint, "database:main")
	promote(http.StatusBadRequest, plan.Fingerprint, "service:nope")
	if got := promote(http.StatusBadRequest, plan.Fingerprint, "service:worker"); !strings.Contains(got, "cache") {
		t.Errorf("promoting worker alone = %s, want it to name cache", got)
	}
	// A change in production after the review counts too.
	ts.call(t, "PUT", ts.path+"/services/"+ts.resources(t, api.EnvironmentId)["legacy"].Id, `{"name":"old","image":"old","port":80}`, http.StatusOK, nil)
	promote(http.StatusConflict, plan.Fingerprint, "service:api")
	if got := ts.image(t, api.Namespace, api.ResourceName); got != "api:1" {
		t.Errorf("a refused promotion deployed %s", got)
	}

	before := ts.env(t, api.Namespace, api.ResourceName)
	appEnv := ts.env(t, app.Namespace, app.ResourceName)
	plan, _ = review()
	promote(http.StatusAccepted, plan.Fingerprint, "service:api", "github_service:app", "service:worker", "database:cache")
	var prod map[string]store.EnvironmentResource
	eventually(t, "production is deployed", func() bool {
		prod = ts.resources(t, api.EnvironmentId)
		g, err := ts.store.GetGithubServiceById(app.Id)
		return err == nil && g.CommitSHA == "tip-of-develop" && prod["worker"].Id != "" &&
			ts.image(t, api.Namespace, prod["worker"].ResourceName) == "worker:1"
	})
	// api has a volume, so it's replaced after its image is pulled.
	if now := prod["api"]; now.Id != api.Id || now.Port != 8081 || now.PublicDomain != api.PublicDomain {
		t.Errorf("api after the promotion = %+v, want its domain kept", now)
	}
	if got := ts.env(t, api.Namespace, api.ResourceName); !maps.Equal(got, before) {
		t.Errorf("api's variables = %v, want %v", got, before)
	}
	if got := ts.env(t, app.Namespace, app.ResourceName); !maps.Equal(got, appEnv) {
		t.Errorf("app's variables = %v, want %v", got, appEnv)
	}
	if prod["main"] != main {
		t.Errorf("main = %+v, want it untouched", prod["main"])
	}
	if prod["old"].Id == "" {
		t.Error("a promotion deleted a service that's only in production")
	}
	worker := prod["worker"]
	want := map[string]string{
		"CACHE": "postgresql://app:password-of-" + prod["cache"].ResourceName + "@" + prod["cache"].PrivateDomain + "/app",
		"MAIN":  main.PrivateDomain,
		"MODE":  "fast",
	}
	if got := ts.env(t, worker.Namespace, worker.ResourceName); !maps.Equal(got, want) {
		t.Errorf("worker's variables = %v, want %v", got, want)
	}
	if worker.PublicDomain == "" || worker.PublicDomain == ts.resources(t, staging.Id)["worker"].PublicDomain {
		t.Errorf("worker's domain = %q, want a new one", worker.PublicDomain)
	}
	ts.mu.Lock()
	build := ts.builds[len(ts.builds)-1]
	ts.mu.Unlock()
	if build.Commit != "tip-of-develop" || !build.CommitRequired || string(build.Env["API"]) != appEnv["API"] {
		t.Errorf("build = %+v, want staging's commit with production's variables", build)
	}
	if _, items := review(); items["worker"].Action != promoteUnchanged || items["app"].Action != promoteUnchanged || items["api"].Action != promoteUnchanged {
		t.Errorf("after the promotion: %+v", items)
	}
}

func TestIntegrationPromotionIsRefused(t *testing.T) {
	ts := newTestServer(t)
	prod := ts.production(t)
	preview, err := ts.store.EnsurePreviewEnvironment(ts.project.Id, 7)
	if err != nil {
		t.Fatal(err)
	}
	for _, env := range []store.EnvironmentsTable{prod, preview} {
		path := ts.path + "/environments/" + env.Id + "/promotion"
		ts.call(t, "GET", path, "", http.StatusBadRequest, nil)
		ts.call(t, "POST", path, `{}`, http.StatusBadRequest, nil)
	}
	other, err := ts.store.CreateProject(ts.user, "other-"+ts.suffix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ts.store.DeleteProject(ts.user, other.Id) })
	foreign, err := ts.store.CreateEnvironment(other.Id, "staging")
	if err != nil {
		t.Fatal(err)
	}
	ts.call(t, "GET", ts.path+"/environments/"+foreign.Id+"/promotion", "", http.StatusNotFound, nil)
	ts.call(t, "POST", ts.path+"/environments/"+foreign.Id+"/promotion", `{}`, http.StatusNotFound, nil)
}

func TestGithubItem(t *testing.T) {
	source := store.GithubServicesTable{Id: "s", GithubConnectionId: "c", RepoId: 1, RepoName: "me/app", RootDir: ".", CommitSHA: "new", Port: 80}
	with := func(edit func(*store.GithubServicesTable)) store.GithubServicesTable {
		g := source
		edit(&g)
		return g
	}
	for name, tt := range map[string]struct {
		source, copy store.GithubServicesTable
		want         string
	}{
		"new":            {source, store.GithubServicesTable{}, promoteCreate},
		"same":           {source, source, promoteUnchanged},
		"root dir alias": {source, with(func(g *store.GithubServicesTable) { g.RootDir = "" }), promoteUnchanged},
		"new commit":     {source, with(func(g *store.GithubServicesTable) { g.CommitSHA = "old" }), promoteUpdate},
		"other repo":     {source, with(func(g *store.GithubServicesTable) { g.RepoId = 2 }), promoteBlocked},
		"other root dir": {source, with(func(g *store.GithubServicesTable) { g.RootDir = "web" }), promoteBlocked},
		"no commit":      {with(func(g *store.GithubServicesTable) { g.CommitSHA = "" }), source, promoteBlocked},
		"disconnected":   {source, with(func(g *store.GithubServicesTable) { g.GithubConnectionId = "" }), promoteBlocked},
	} {
		got := githubItem(copyOf[store.GithubServicesTable]{tt.source, tt.copy})
		if got.Action != tt.want || (got.Reason != "") != (tt.want == promoteBlocked) {
			t.Errorf("%s = %+v, want %s", name, got, tt.want)
		}
	}
}

func TestIntegrationContainerDatabases(t *testing.T) {
	ts := newTestServer(t)
	for engine, scheme := range map[string]string{"redis": "redis://default:", "mongodb": "mongodb://app:"} {
		ts.call(t, "POST", ts.path+"/databases", `{"name":"`+engine+`","engine":"`+engine+`","storage_gb":2}`, http.StatusCreated, nil)
		row := ts.resources(t, ts.production(t).Id)[engine]
		deployed := func() bool {
			_, err := ts.cs.AppsV1().Deployments(row.Namespace).Get(context.Background(), row.ResourceName, metav1.GetOptions{})
			return err == nil
		}
		if !deployed() {
			t.Fatalf("%s wasn't deployed", engine)
		}

		var database DatabaseResponse
		ts.call(t, "GET", "/databases/"+row.Id, "", http.StatusOK, &database)
		if database.Status != "pending" || !strings.HasPrefix(database.Env["uri"], scheme) {
			t.Errorf("%s = %+v", engine, database)
		}
		if database.Env["host"] != database.InternalDomain {
			t.Errorf("%s: host = %q, but the internal domain is %q", engine, database.Env["host"], database.InternalDomain)
		}
		ts.call(t, "PUT", ts.path+"/databases/"+row.Id, `{"name":"`+engine+`","engine":"`+engine+`","storage_gb":9}`, http.StatusOK, nil)

		staging := ts.create(t, `{"name":"staging-`+engine+`","copy_from":"`+row.EnvironmentId+`"}`)
		copied := ts.resources(t, staging.Id)[engine]
		eventually(t, "the "+engine+" copy has its own credentials", func() bool {
			password := ts.env(t, copied.Namespace, copied.ResourceName+"-app")["password"]
			return password != "" && password != database.Env["password"]
		})

		ts.call(t, "DELETE", ts.path+"/databases/"+row.Id, "", http.StatusNoContent, nil)
		if deployed() {
			t.Errorf("%s still runs after it was deleted", engine)
		}
	}
}

func TestIntegrationPromotionBlocksAnotherEngine(t *testing.T) {
	ts := newTestServer(t)
	ts.call(t, "POST", ts.path+"/databases", `{"name":"main","engine":"postgres"}`, http.StatusCreated, nil)
	staging := ts.create(t, `{"name":"staging"}`)
	in := `,"environment_id":"` + staging.Id + `"}`
	ts.call(t, "POST", ts.path+"/databases", `{"name":"main","engine":"redis"`+in, http.StatusCreated, nil)
	main := ts.resources(t, staging.Id)["main"]
	ts.call(t, "POST", ts.path+"/services", `{"name":"worker","image":"worker:1","port":9000,"env":"CACHE=`+main.PrivateDomain+`"`+in, http.StatusCreated, nil)

	path := ts.path + "/environments/" + staging.Id + "/promotion"
	var plan PromotionResponse
	ts.call(t, "GET", path, "", http.StatusOK, &plan)
	items := byName(plan.Items, func(i PromotionItem) string { return i.Name })
	if got := items["main"]; got.Action != promoteBlocked || !slices.Equal(got.Changes, []PromotionChange{{"engine", "postgres", "redis"}}) {
		t.Errorf("main = %+v", got)
	}
	if got := items["worker"].Requires; !slices.Equal(got, []string{"database:main"}) {
		t.Errorf("worker requires %v", got)
	}
	body, _ := json.Marshal(PromotionRequest{Fingerprint: plan.Fingerprint, Items: []string{"service:worker"}})
	ts.call(t, "POST", path, string(body), http.StatusBadRequest, nil)
}

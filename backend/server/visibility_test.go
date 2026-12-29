package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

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
	"github.com/timmyjinks/tysoncloud/util"
)

func TestIntegrationPrivateServices(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := store.New(pool)

	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	user := "user_" + hex.EncodeToString(suffix)
	p, err := s.CreateProject(user, "private-"+hex.EncodeToString(suffix))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteProject(user, p.Id) })

	cs := fake.NewClientset()
	cs.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		review := action.(k8stesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview).DeepCopy()
		review.Status.Allowed = true
		return true, review, nil
	})
	gw := gatewayfake.NewClientset()
	f := newFakeClerk(t)
	app := &Application{
		Store:  s,
		Deploy: deploy.NewDeployService(kubernetes.NewKubernetesServiceWithClients("10.0.0.1", cs, gw, dynamicfake.NewSimpleDynamicClient(runtime.NewScheme()))),
		Github: gh.NewService(config.Github{}, config.Registry{URL: "registry:5000"}),
		Config: config.Config{Server: config.Server{ClerkOAuthClientID: testOAuthClient}},
	}
	router := Mount(app)
	token := f.token(t, "at+jwt", jwt.MapClaims{"client_id": testOAuthClient, "sub": user})
	call := func(method, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: status = %d, want %d: %s", method, path, rec.Code, want, rec.Body)
		}
		return rec.Body.String()
	}
	hostname := func(namespace, name string) string {
		t.Helper()
		route, err := gw.GatewayV1().HTTPRoutes(namespace).Get(context.Background(), name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		return string(route.Spec.Hostnames[0])
	}
	project, namespace := "/projects/"+p.Id, "proj-"+p.Id
	services := func() map[string]ServiceResponse {
		t.Helper()
		var list []ServiceResponse
		if err := json.Unmarshal([]byte(call("GET", project+"/services", "", http.StatusOK)), &list); err != nil {
			t.Fatal(err)
		}
		out := map[string]ServiceResponse{}
		for _, svc := range list {
			out[svc.Name] = svc
		}
		return out
	}
	check := func(when string, svc ServiceResponse, public bool, domain string) {
		t.Helper()
		if svc.Public != public || svc.PublicDomain != domain {
			t.Errorf("%s: API says public = %v on %q, want %v on %q", when, svc.Public, svc.PublicDomain, public, domain)
		}
		want := ""
		if public {
			want = domain
		}
		if got := hostname(namespace, "svc-"+svc.Id); got != want {
			t.Errorf("%s: route hostname = %q, want %q", when, got, want)
		}
	}

	if body := call("GET", "/features", "", http.StatusOK); !strings.Contains(body, `"private_services":true`) || !strings.Contains(body, `"previous_logs":true`) {
		t.Errorf("features = %s", body)
	}

	call("POST", project+"/services", `{"name":"web","image":"nginx","port":80}`, http.StatusCreated)
	web := services()["web"]
	check("default", web, true, "tc-"+web.Id+".tysonjenkins.dev")

	call("POST", project+"/services", `{"name":"cache","image":"redis","port":6379,"public":false}`, http.StatusCreated)
	cache := services()["cache"]
	generated := "tc-" + cache.Id + ".tysonjenkins.dev"
	check("created private", cache, false, generated)

	custom := "cache-" + hex.EncodeToString(suffix)
	put := func(name, extra string) {
		t.Helper()
		call("PUT", project+"/services/"+cache.Id, `{"name":"`+name+`","image":"redis","port":6379,"env":""`+extra+`}`, http.StatusOK)
	}
	put("cache", "")
	check("edit by an older client", services()["cache"], false, generated)
	put("cache", `,"domain":"`+custom+`"`)
	check("domain set while private", services()["cache"], false, "tc-"+custom+".tysonjenkins.dev")
	put("cache", `,"domain":"`+custom+`","public":true`)
	check("made public", services()["cache"], true, "tc-"+custom+".tysonjenkins.dev")

	app.deployProjectPreview(p.Id, nil, pullRequest{Number: 7})
	pr7 := func() store.EnvironmentsTable {
		t.Helper()
		envs, err := s.GetEnvironments(p.Id)
		if err != nil || len(envs) != 2 {
			t.Fatalf("environments = %v, %v; want production and a preview", envs, err)
		}
		return envs[1]
	}
	previewCopy := func(name string) store.ServicesTable {
		t.Helper()
		list, err := s.GetServices(pr7().Id)
		if err != nil {
			t.Fatal(err)
		}
		for _, svc := range list {
			if svc.Name == name {
				return svc
			}
		}
		t.Fatalf("no preview copy of %s", name)
		return store.ServicesTable{}
	}
	preview := func(name string) string {
		t.Helper()
		c := previewCopy(name)
		return hostname(c.Namespace, c.ResourceName)
	}
	if preview("web") == "" || preview("cache") == "" {
		t.Error("previews of public services have no route")
	}

	put("renamed", `,"domain":"`+custom+`","public":false`)
	check("made private", services()["renamed"], false, "tc-"+custom+".tysonjenkins.dev")
	if preview("cache") != "" || preview("web") == "" {
		t.Errorf("preview routes: cache %q, web %q; want only web", preview("cache"), preview("web"))
	}
	put("cache", `,"domain":"`+custom+`"`)
	app.deployProjectPreview(p.Id, nil, pullRequest{Number: 7})
	if preview("cache") != "" {
		t.Error("redeploying the preview made it public")
	}

	body := call("PUT", fmt.Sprintf("%s/preview_environments/%s/services/%s", project, pr7().Id, previewCopy("cache").Id), `{"port":6380}`, http.StatusOK)
	var edited PreviewEnvironmentServiceResponse
	if err := json.Unmarshal([]byte(body), &edited); err != nil {
		t.Fatal(err)
	}
	if edited.Public || edited.URL != "" || edited.Hostname != "" || edited.Env[util.PreviewURLKey] != "" || preview("cache") != "" {
		t.Errorf("edited private preview = %+v, route %q", edited, preview("cache"))
	}

	content, _ := json.Marshal(map[string]string{"content": "[[services]]\nname = \"queue\"\nimage = \"redis\"\nport = 6379\npublic = false\n\n[[services]]\nname = \"site\"\nimage = \"nginx\"\nport = 80\n"})
	call("POST", project+"/config", string(content), http.StatusCreated)
	queue, site := services()["queue"], services()["site"]
	check("config private", queue, false, "tc-"+queue.Id+".tysonjenkins.dev")
	check("config default", site, true, "tc-"+site.Id+".tysonjenkins.dev")

	var installation int64
	for _, b := range suffix {
		installation = installation<<8 | int64(b)
	}
	if err := s.CreateGithubConnection(user, installation); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteGithubConnectionByInstallationId(fmt.Sprint(installation)) })
	conn, err := s.GetGithubConnection(user)
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.CreateGithubService(user, p.Id, "", "app", conn.Id, "me/app", installation, "/", "main", nil, 3000, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		extra string
		want  bool
	}{{"", true}, {`,"public":false`, false}, {"", false}, {`,"public":true`, true}} {
		var got GithubServiceResponse
		body := call("PUT", project+"/github_services/"+g.Id, `{"name":"app","port":3000,"env":""`+step.extra+`}`, http.StatusOK)
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatal(err)
		}
		if routed := hostname(namespace, g.ResourceName) != ""; got.Public != step.want || routed != step.want {
			t.Errorf("github edit %q: public = %v, route = %v, want %v", step.extra, got.Public, routed, step.want)
		}
	}
}

func TestPrivatePreviewComment(t *testing.T) {
	body := renderPreviewMainComment("m", "me/repo", 7, "abc", []previewCommentLine{{ServiceID: "a", Name: "cache", Status: "running", Private: true}}, nil)
	if !strings.Contains(body, "`cache` (`abc`): private") || strings.Contains(body, "https://") {
		t.Errorf("comment = %s", body)
	}
}

func TestIsPublicDefaultsToTrue(t *testing.T) {
	yes, no := true, false
	if !isPublic(nil) || !isPublic(&yes) || isPublic(&no) {
		t.Error("only an explicit false should be private")
	}
}

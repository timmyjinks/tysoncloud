package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/kubernetes"
	"github.com/timmyjinks/tysoncloud/store"
)

const (
	servicesQuery       = "join docker_services d"
	githubServicesQuery = "join github_services g"
	databasesQuery      = "join databases d"
)

type queryTracer struct {
	mu      sync.Mutex
	queries []string
	fail    string
	onQuery func(sql string)
}

func (q *queryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	q.mu.Lock()
	q.queries = append(q.queries, data.SQL)
	fail, onQuery := q.fail != "" && strings.Contains(data.SQL, q.fail), q.onQuery
	q.mu.Unlock()
	if onQuery != nil {
		onQuery(data.SQL)
	}
	if fail {
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		return ctx
	}
	return ctx
}

func (q *queryTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (q *queryTracer) take() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	taken := q.queries
	q.queries = nil
	return taken
}

func (ts *testServer) trace(t *testing.T, maxConns int32) *queryTracer {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	tracer := &queryTracer{}
	cfg.ConnConfig.Tracer = tracer
	cfg.MaxConns = maxConns
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ts.app.Store = store.New(pool)
	return tracer
}

func (ts *testServer) seedServices(t *testing.T) (staging store.EnvironmentsTable) {
	t.Helper()
	staging = ts.create(t, `{"name":"staging"}`)
	conn := ts.connection(t)
	for _, env := range []store.EnvironmentsTable{ts.production(t), staging} {
		for _, name := range []string{"web", "api"} {
			if _, err := ts.store.CreateService(ts.user, ts.project.Id, env.Id, name, env.Name+"/"+name, nil, 80, name == "web"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := ts.store.CreateGithubService(ts.user, ts.project.Id, env.Id, "app", conn.Id, "me/app", 1, "/", "", nil, 3000, true); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"main", "missing"} {
			db, err := ts.store.CreateDatabase(ts.user, ts.project.Id, env.Id, name, "postgres", 5432, 1)
			if err != nil {
				t.Fatal(err)
			}
			if name == "missing" {
				continue
			}
			clusters := ts.dyn.Resource(schema.GroupVersionResource{Group: "postgresql.cnpg.io", Version: "v1", Resource: "clusters"})
			if _, err := clusters.Namespace(env.Namespace).Create(context.Background(), &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "postgresql.cnpg.io/v1",
				"kind":       "Cluster",
				"metadata":   map[string]any{"name": db.ResourceName, "namespace": env.Namespace},
				"status":     map[string]any{"readyInstances": int64(1)},
			}}, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return staging
}

func (ts *testServer) addProject(t *testing.T, user, name string) (store.ProjectsTable, store.EnvironmentsTable) {
	t.Helper()
	project, err := ts.store.CreateProject(user, name+"-"+ts.suffix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ts.store.DeleteProject(user, project.Id) })
	production, err := ts.store.GetProductionEnvironment(project.Id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.CreateService(user, project.Id, "", "web", "nginx", nil, 80, true); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.CreateDatabase(user, project.Id, "", "main", "postgres", 5432, 1); err != nil {
		t.Fatal(err)
	}
	return project, production
}

type item = map[string]any

func (ts *testServer) expected(t *testing.T, project store.ProjectsTable) []item {
	t.Helper()
	path := "/projects/" + project.Id
	var envs []EnvironmentResponse
	ts.call(t, "GET", path+"/environments", "", http.StatusOK, &envs)
	items := []item{}
	for _, env := range envs {
		for _, list := range [][2]string{{"docker", "/services"}, {"github", "/github_services"}, {"database", "/databases"}} {
			var found []item
			ts.call(t, "GET", path+list[1]+"?environment="+env.Id, "", http.StatusOK, &found)
			for _, one := range found {
				one["kind"], one["project_name"], one["environment_name"] = list[0], project.Name, env.Name
				items = append(items, one)
			}
		}
	}
	return items
}

func TestIntegrationProjectWithoutInclude(t *testing.T) {
	ts := newTestServer(t)
	ts.seedServices(t)
	want := `{"id":"` + ts.project.Id + `","name":"` + ts.project.Name + `","preview_base_environment_id":""}` + "\n"
	for _, query := range []string{"", "?include=", "?environment=nope"} {
		if got := ts.call(t, "GET", ts.path+query, "", http.StatusOK, nil); got != want {
			t.Errorf("project%s = %s, want %s", query, got, want)
		}
	}
}

func TestIntegrationProjectInclude(t *testing.T) {
	ts := newTestServer(t)
	staging := ts.seedServices(t)
	production := ts.production(t)
	preview, err := ts.store.EnsurePreviewEnvironment(ts.project.Id, 12)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.CreateService(ts.user, ts.project.Id, preview.Id, "web", "nginx", nil, 80, true); err != nil {
		t.Fatal(err)
	}
	ts.addProject(t, ts.user, "second")

	var project, environments any
	ts.call(t, "GET", ts.path, "", http.StatusOK, &project)
	ts.call(t, "GET", ts.path+"/environments", "", http.StatusOK, &environments)
	all := ts.expected(t, ts.project)

	for query, tt := range map[string]struct {
		environments bool
		services     int
		in           []string
	}{
		"?include=environments":                                      {true, -1, nil},
		"?include=environments&environment=staging":                  {true, -1, nil},
		"?include=services":                                          {false, 11, nil},
		"?include=environments,services":                             {true, 11, nil},
		"?include=services,environments,services":                    {true, 11, nil},
		"?include=services&environment=production":                   {false, 5, []string{production.Id}},
		"?include=services&environment=" + production.Id:             {false, 5, []string{production.Id}},
		"?include=environments,services&environment=staging":         {true, 5, []string{staging.Id}},
		"?include=environments,services&environment=" + staging.Id:   {true, 5, []string{staging.Id}},
		"?include=environments,services&environment=" + preview.Name: {true, 1, []string{preview.Id}},
	} {
		var got item
		ts.call(t, "GET", ts.path+query, "", http.StatusOK, &got)
		if included, ok := got["environments"]; ok != tt.environments || ok && !reflect.DeepEqual(included, environments) {
			t.Errorf("%s: environments = %v, want %v", query, included, environments)
		}
		services, ok := got["services"].([]any)
		if ok != (tt.services >= 0) || ok && len(services) != tt.services {
			t.Errorf("%s: %d services, want %d", query, len(services), tt.services)
		}
		if ok {
			want := slices.DeleteFunc(slices.Clone(all), func(svc item) bool {
				return tt.in != nil && !slices.Contains(tt.in, svc["environment_id"].(string))
			})
			for i, svc := range services {
				if !reflect.DeepEqual(svc, want[i]) {
					t.Errorf("%s: service %d = %v, want %v", query, i, svc, want[i])
				}
			}
		}
		delete(got, "environments")
		delete(got, "services")
		if !reflect.DeepEqual(got, project) {
			t.Errorf("%s: project = %v, want %v", query, got, project)
		}
	}
}

func TestIntegrationProjectIncludeQueries(t *testing.T) {
	ts := newTestServer(t)
	ts.seedServices(t)
	tracer := ts.trace(t, 1)
	for query, want := range map[string]int{
		"":                               1,
		"?include=environments":          3,
		"?include=services":              5,
		"?include=environments,services": 6,
		"?include=environments,services&environment=staging": 6,
	} {
		ts.call(t, "GET", ts.path+query, "", http.StatusOK, nil)
		if got := tracer.take(); len(got) != want {
			t.Errorf("project%s ran %d queries, want %d:\n%s", query, len(got), want, strings.Join(got, "\n"))
		}
	}
}

func TestIntegrationProjectIncludeLoadsTogether(t *testing.T) {
	ts := newTestServer(t)
	tracer := ts.trace(t, 6)
	var waiting sync.WaitGroup
	waiting.Add(5)
	together := make(chan struct{})
	go func() {
		waiting.Wait()
		close(together)
	}()
	tracer.onQuery = func(sql string) {
		if strings.Contains(sql, "where p.id = $1 and p.user_id = $2") {
			return
		}
		waiting.Done()
		select {
		case <-together:
		case <-time.After(10 * time.Second):
			t.Error("the lists aren't loaded at the same time")
		}
	}
	ts.call(t, "GET", ts.path+"?include=environments,services", "", http.StatusOK, nil)
}

func TestIntegrationEmptyProjectInclude(t *testing.T) {
	ts := newTestServer(t)
	var got map[string]json.RawMessage
	ts.call(t, "GET", ts.path+"?include=services", "", http.StatusOK, &got)
	if string(got["services"]) != "[]" {
		t.Errorf("services = %s, want []", got["services"])
	}
	if actions := ts.dyn.Actions(); len(actions) != 0 {
		t.Errorf("asked the cluster about %v", actions)
	}
}

func TestIntegrationProjectIncludeRejects(t *testing.T) {
	ts := newTestServer(t)
	ts.seedServices(t)
	other, foreign := ts.addProject(t, "other_"+ts.suffix, "foreign")
	tracer := ts.trace(t, 4)
	ts.dyn.ClearActions()

	for _, include := range []string{"databases", "services,nope", "Services", "environments;services"} {
		ts.call(t, "GET", ts.path+"?include="+url.QueryEscape(include), "", http.StatusBadRequest, nil)
	}
	tracer.take()
	for _, id := range []string{other.Id, other.Name, "00000000-0000-0000-0000-000000000000", "not-an-id"} {
		want := ts.call(t, "GET", "/projects/"+id, "", http.StatusNotFound, nil)
		tracer.take()
		if got := ts.call(t, "GET", "/projects/"+id+"?include=environments,services", "", http.StatusNotFound, nil); got != want {
			t.Errorf("project %s = %s, want %s", id, got, want)
		}
		if got := tracer.take(); len(got) != 1 {
			t.Errorf("project %s: ran %d queries, want only the ownership check", id, len(got))
		}
	}
	for _, environment := range []string{foreign.Id, "00000000-0000-0000-0000-000000000000", "nope", "' or true --"} {
		got := ts.call(t, "GET", ts.path+"?include=services&environment="+url.QueryEscape(environment), "", http.StatusNotFound, nil)
		if !strings.Contains(got, msgEnvironmentNotFound) {
			t.Errorf("environment %s = %s", environment, got)
		}
	}
	if actions := ts.dyn.Actions(); len(actions) != 0 {
		t.Errorf("asked the cluster about %v", actions)
	}
}

func TestIntegrationProjectIncludeFails(t *testing.T) {
	ts := newTestServer(t)
	tracer := ts.trace(t, 6)
	for query, message := range map[string]string{
		"order by e.name = 'production' desc": "Couldn't load the project's environments.",
		"count(*) as resources":               "Couldn't load the project's environments.",
		servicesQuery:                         "Couldn't load the project's services.",
		githubServicesQuery:                   "Couldn't load the project's services.",
		databasesQuery:                        "Couldn't load the project's services.",
	} {
		tracer.mu.Lock()
		tracer.fail = query
		tracer.mu.Unlock()
		if got := ts.call(t, "GET", ts.path+"?include=environments,services", "", http.StatusInternalServerError, nil); !strings.Contains(got, message) {
			t.Errorf("%q fails: %s, want %q", query, got, message)
		}
	}
}

func (ts *testServer) checkUnknownDatabases(t *testing.T) {
	t.Helper()
	var project struct{ Services []item }
	ts.call(t, "GET", ts.path+"?include=services", "", http.StatusOK, &project)
	databases := 0
	for _, svc := range project.Services {
		if svc["kind"] != "database" {
			continue
		}
		databases++
		if svc["status"] != kubernetes.DatabaseUnknown || svc["status_reason"] == nil {
			t.Errorf("%s = %s %q, want unknown with a reason", svc["name"], svc["status"], svc["status_reason"])
		}
	}
	if databases != 4 || len(project.Services) != 10 {
		t.Fatalf("%d databases in %d services, want 4 in 10", databases, len(project.Services))
	}
}

func TestIntegrationProjectIncludeWithoutCluster(t *testing.T) {
	ts := newTestServer(t)
	ts.seedServices(t)
	ts.dyn.PrependReactor("list", "clusters", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("connection refused")
	})
	ts.checkUnknownDatabases(t)
}

func (ts *testServer) hangCluster(t *testing.T) {
	t.Helper()
	cluster := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(cluster.Close)
	dyn, err := dynamic.NewForConfig(&rest.Config{Host: cluster.URL, QPS: -1})
	if err != nil {
		t.Fatal(err)
	}
	ts.app.Deploy = deploy.NewDeployService(kubernetes.NewKubernetesServiceWithClients("", fake.NewClientset(), nil, dyn))
}

func TestIntegrationProjectIncludeWithSlowCluster(t *testing.T) {
	ts := newTestServer(t)
	ts.seedServices(t)
	ts.hangCluster(t)
	start := time.Now()
	ts.checkUnknownDatabases(t)
	if took := time.Since(start); took < databaseStatusTimeout || took > databaseStatusTimeout+2*time.Second {
		t.Errorf("took %s, want about %s", took, databaseStatusTimeout)
	}
}

func TestIntegrationProjectIncludeAsksClusterOncePerNamespace(t *testing.T) {
	ts := newTestServer(t)
	ts.seedServices(t)
	for query, want := range map[string]int{"?include=environments": 0, "?include=services": 2, "?include=services&environment=staging": 1} {
		ts.dyn.ClearActions()
		ts.call(t, "GET", ts.path+query, "", http.StatusOK, nil)
		if got := ts.dyn.Actions(); len(got) != want {
			t.Errorf("%s asked the cluster %v, want %d requests", query, got, want)
		}
	}
}

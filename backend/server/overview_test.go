package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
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
	servicesQuery       = "from services s"
	githubServicesQuery = "from github_services g"
	databasesQuery      = "from databases d"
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

var overviewParts = map[string]string{
	"project":         "",
	"environments":    "/environments",
	"services":        "/services",
	"github_services": "/github_services",
	"databases":       "/databases",
}

func (ts *testServer) checkOverviewMatches(t *testing.T, query string) map[string]json.RawMessage {
	t.Helper()
	var overview map[string]json.RawMessage
	ts.call(t, "GET", ts.path+"/overview"+query, "", http.StatusOK, &overview)
	if len(overview) != len(overviewParts) {
		t.Errorf("overview%s has %d parts, want %d", query, len(overview), len(overviewParts))
	}
	for part, path := range overviewParts {
		if want := strings.TrimSpace(ts.call(t, "GET", ts.path+path+query, "", http.StatusOK, nil)); string(overview[part]) != want {
			t.Errorf("overview%s %s =\n%s\nwant\n%s", query, part, overview[part], want)
		}
	}
	return overview
}

func (ts *testServer) seedOverview(t *testing.T) (staging store.EnvironmentsTable) {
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

func TestIntegrationOverviewMatchesEndpoints(t *testing.T) {
	ts := newTestServer(t)
	staging := ts.seedOverview(t)

	for query, env := range map[string]store.EnvironmentsTable{
		"":                                    ts.production(t),
		"?environment=":                       ts.production(t),
		"?environment=" + ts.production(t).Id: ts.production(t),
		"?environment=" + staging.Id:          staging,
	} {
		overview := ts.checkOverviewMatches(t, query)
		var services []ServiceResponse
		if err := json.Unmarshal(overview["services"], &services); err != nil || len(services) != 2 {
			t.Fatalf("services%s = %s, %v", query, overview["services"], err)
		}
		for _, svc := range services {
			if svc.EnvironmentId != env.Id {
				t.Errorf("services%s are from environment %s, want %s", query, svc.EnvironmentId, env.Id)
			}
		}
		var databases []DatabaseResponse
		if err := json.Unmarshal(overview["databases"], &databases); err != nil {
			t.Fatal(err)
		}
		statuses := byName(databases, func(d DatabaseResponse) string { return d.Name })
		if statuses["main"].Status != kubernetes.DatabaseRunning || statuses["missing"].Status != kubernetes.DatabaseFailed {
			t.Errorf("databases%s = %+v", query, databases)
		}
	}
}

func TestIntegrationOverviewQueries(t *testing.T) {
	ts := newTestServer(t)
	ts.seedOverview(t)
	tracer := ts.trace(t, 1)

	for _, path := range overviewParts {
		ts.call(t, "GET", ts.path+path, "", http.StatusOK, nil)
	}
	if got := tracer.take(); len(got) != 14 {
		t.Errorf("the separate endpoints ran %d queries, want 14:\n%s", len(got), strings.Join(got, "\n"))
	}
	ts.call(t, "GET", ts.path+"/overview", "", http.StatusOK, nil)
	if got := tracer.take(); len(got) != 6 {
		t.Errorf("the overview ran %d queries, want 6:\n%s", len(got), strings.Join(got, "\n"))
	}
}

func TestIntegrationOverviewLoadsListsTogether(t *testing.T) {
	ts := newTestServer(t)
	tracer := ts.trace(t, 4)
	var waiting sync.WaitGroup
	waiting.Add(3)
	together := make(chan struct{})
	go func() {
		waiting.Wait()
		close(together)
	}()
	tracer.onQuery = func(sql string) {
		if !strings.Contains(sql, servicesQuery) && !strings.Contains(sql, githubServicesQuery) && !strings.Contains(sql, databasesQuery) {
			return
		}
		waiting.Done()
		select {
		case <-together:
		case <-time.After(10 * time.Second):
			t.Error("the services, GitHub services and databases aren't loaded at the same time")
		}
	}
	ts.call(t, "GET", ts.path+"/overview", "", http.StatusOK, nil)
}

func TestIntegrationOverviewOfEmptyProject(t *testing.T) {
	ts := newTestServer(t)
	overview := ts.checkOverviewMatches(t, "")
	for _, part := range []string{"services", "github_services", "databases"} {
		if string(overview[part]) != "[]" {
			t.Errorf("%s = %s, want []", part, overview[part])
		}
	}
}

func TestIntegrationOverviewNotFound(t *testing.T) {
	ts := newTestServer(t)
	other, err := ts.store.CreateProject("other_"+ts.suffix, "other-"+ts.suffix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ts.store.DeleteProject("other_"+ts.suffix, other.Id) })
	foreign, err := ts.store.GetProductionEnvironment(other.Id)
	if err != nil {
		t.Fatal(err)
	}
	tracer := ts.trace(t, 4)

	for _, id := range []string{other.Id, "00000000-0000-0000-0000-000000000000", "not-an-id"} {
		want := ts.call(t, "GET", "/projects/"+id, "", http.StatusNotFound, nil)
		tracer.take()
		if got := ts.call(t, "GET", "/projects/"+id+"/overview", "", http.StatusNotFound, nil); got != want {
			t.Errorf("overview of project %s = %s, want %s", id, got, want)
		}
		if got := tracer.take(); len(got) != 1 {
			t.Errorf("project %s: ran %d queries, want only the ownership check", id, len(got))
		}
	}
	for _, id := range []string{foreign.Id, "00000000-0000-0000-0000-000000000000", "not-an-id", "production"} {
		want := ts.call(t, "GET", ts.path+"/services?environment="+id, "", http.StatusNotFound, nil)
		tracer.take()
		if got := ts.call(t, "GET", ts.path+"/overview?environment="+id, "", http.StatusNotFound, nil); got != want {
			t.Errorf("overview of environment %s = %s, want %s", id, got, want)
		}
		if slices.ContainsFunc(tracer.take(), func(sql string) bool {
			return strings.Contains(sql, servicesQuery) || strings.Contains(sql, githubServicesQuery) || strings.Contains(sql, databasesQuery)
		}) {
			t.Errorf("environment %s: loaded resources before it was found in the project", id)
		}
	}
	if actions := ts.dyn.Actions(); len(actions) != 0 {
		t.Errorf("asked the cluster about %v", actions)
	}
}

func TestIntegrationOverviewFailsLikeItsParts(t *testing.T) {
	ts := newTestServer(t)
	tracer := ts.trace(t, 4)
	for query, endpoint := range map[string]string{
		"order by e.name = 'production'": "/environments",
		"count(*) as resources":          "/environments",
		servicesQuery:                    "/services",
		githubServicesQuery:              "/github_services",
		databasesQuery:                   "/databases",
	} {
		tracer.mu.Lock()
		tracer.fail = query
		tracer.mu.Unlock()
		want := ts.call(t, "GET", ts.path+endpoint, "", http.StatusInternalServerError, nil)
		if got := ts.call(t, "GET", ts.path+"/overview", "", http.StatusInternalServerError, nil); got != want {
			t.Errorf("%q fails: overview = %s, want %s", query, got, want)
		}
	}
}

func (ts *testServer) checkUnknownDatabases(t *testing.T) {
	t.Helper()
	var overview ProjectOverviewResponse
	ts.call(t, "GET", ts.path+"/overview", "", http.StatusOK, &overview)
	if len(overview.Services) != 2 || len(overview.GithubServices) != 1 || len(overview.Databases) != 2 {
		t.Fatalf("overview = %+v", overview)
	}
	for _, db := range overview.Databases {
		if db.Status != kubernetes.DatabaseUnknown || db.StatusReason == "" {
			t.Errorf("%s = %s %q, want unknown with a reason", db.Name, db.Status, db.StatusReason)
		}
	}
}

func TestIntegrationOverviewWithoutCluster(t *testing.T) {
	ts := newTestServer(t)
	ts.seedOverview(t)
	ts.dyn.PrependReactor("list", "clusters", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("connection refused")
	})
	ts.checkUnknownDatabases(t)
	ts.checkOverviewMatches(t, "")
}

func TestIntegrationOverviewWithSlowCluster(t *testing.T) {
	ts := newTestServer(t)
	ts.seedOverview(t)
	cluster := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(cluster.Close)
	dyn, err := dynamic.NewForConfig(&rest.Config{Host: cluster.URL})
	if err != nil {
		t.Fatal(err)
	}
	ts.app.Deploy = deploy.NewDeployService(kubernetes.NewKubernetesServiceWithClients("", fake.NewClientset(), nil, dyn))

	start := time.Now()
	ts.checkUnknownDatabases(t)
	if took := time.Since(start); took < overviewStatusTimeout || took > overviewStatusTimeout+2*time.Second {
		t.Errorf("took %s, want about %s", took, overviewStatusTimeout)
	}
}

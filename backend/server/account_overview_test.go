package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"

	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/kubernetes"
	"github.com/timmyjinks/tysoncloud/store"
)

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

func (ts *testServer) overview(t *testing.T, query string) (out OverviewResponse) {
	t.Helper()
	ts.call(t, "GET", "/overview"+query, "", http.StatusOK, &out)
	return out
}

func in[T any](items []T, environment string, of func(T) string) []T {
	out := []T{}
	for _, item := range items {
		if of(item) == environment {
			out = append(out, item)
		}
	}
	return out
}

func TestIntegrationAccountOverviewMatchesEndpoints(t *testing.T) {
	ts := newTestServer(t)
	ts.seedOverview(t)
	second, _ := ts.addProject(t, ts.user, "second")
	ts.addProject(t, "other_"+ts.suffix, "foreign")

	overview := ts.overview(t, "")
	var projects []ProjectResponse
	ts.call(t, "GET", "/projects", "", http.StatusOK, &projects)
	if len(projects) != 2 || !reflect.DeepEqual(overview.Projects, projects) {
		t.Fatalf("projects = %+v, want %+v", overview.Projects, projects)
	}

	environments, services, githubServices, databases := 0, 0, 0, 0
	for _, project := range projects {
		path := "/projects/" + project.Id
		var envs []EnvironmentResponse
		ts.call(t, "GET", path+"/environments", "", http.StatusOK, &envs)
		if got := in(overview.Environments, project.Id, func(e EnvironmentResponse) string { return e.ProjectId }); !reflect.DeepEqual(got, envs) {
			t.Errorf("environments of %s = %+v, want %+v", project.Name, got, envs)
		}
		environments += len(envs)
		for _, env := range envs {
			var wantServices []ServiceResponse
			var wantGithub []GithubServiceResponse
			var wantDatabases []DatabaseResponse
			ts.call(t, "GET", path+"/services?environment="+env.Id, "", http.StatusOK, &wantServices)
			ts.call(t, "GET", path+"/github_services?environment="+env.Id, "", http.StatusOK, &wantGithub)
			ts.call(t, "GET", path+"/databases?environment="+env.Id, "", http.StatusOK, &wantDatabases)
			services, githubServices, databases = services+len(wantServices), githubServices+len(wantGithub), databases+len(wantDatabases)
			if got := in(overview.Services, env.Id, func(s ServiceResponse) string { return s.EnvironmentId }); !reflect.DeepEqual(got, wantServices) {
				t.Errorf("services = %+v, want %+v", got, wantServices)
			}
			if got := in(overview.GithubServices, env.Id, func(s GithubServiceResponse) string { return s.EnvironmentId }); !reflect.DeepEqual(got, wantGithub) {
				t.Errorf("GitHub services = %+v, want %+v", got, wantGithub)
			}
			if got := in(overview.Databases, env.Id, func(d DatabaseResponse) string { return d.EnvironmentId }); !reflect.DeepEqual(got, wantDatabases) {
				t.Errorf("databases = %+v, want %+v", got, wantDatabases)
			}
		}
	}
	if environments != 3 || services != 5 || githubServices != 2 || databases != 5 {
		t.Errorf("compared %d environments, %d services, %d GitHub services and %d databases", environments, services, githubServices, databases)
	}
	if len(overview.Environments) != environments || len(overview.Services) != services || len(overview.GithubServices) != githubServices || len(overview.Databases) != databases {
		t.Errorf("the overview has more than the endpoints: %+v", overview)
	}

	for _, ref := range []string{second.Id, second.Name} {
		if got := ts.overview(t, "?project="+ref); len(got.Projects) != 1 || len(got.Environments) != 1 || len(got.Services) != 1 || len(got.Databases) != 1 || got.Projects[0].Id != second.Id {
			t.Errorf("project %s = %+v", ref, got)
		}
	}
}

func TestIntegrationAccountOverviewEnvironment(t *testing.T) {
	ts := newTestServer(t)
	staging := ts.seedOverview(t)
	ts.addProject(t, ts.user, "second")

	for query, want := range map[string][5]int{
		"?environment=production":                       {2, 2, 3, 1, 3},
		"?environment=staging":                          {2, 1, 2, 1, 2},
		"?environment=" + staging.Id:                    {2, 1, 2, 1, 2},
		"?environment=staging&project=" + ts.project.Id: {1, 1, 2, 1, 2},
		"?environment=nope":                             {2, 0, 0, 0, 0},
		"?environment=' or true --":                     {2, 0, 0, 0, 0},
	} {
		o := ts.overview(t, strings.ReplaceAll(query, " ", "%20"))
		if got := [5]int{len(o.Projects), len(o.Environments), len(o.Services), len(o.GithubServices), len(o.Databases)}; got != want {
			t.Errorf("%s = %v, want %v", query, got, want)
		}
	}
}

func TestIntegrationAccountOverviewIsPrivate(t *testing.T) {
	ts := newTestServer(t)
	foreign, production := ts.addProject(t, "other_"+ts.suffix, "foreign")

	for _, query := range []string{"", "?environment=" + production.Id} {
		if o := ts.overview(t, query); len(o.Projects) != 1 || len(o.Services)+len(o.Databases) != 0 {
			t.Errorf("%q shows another user's things: %+v", query, o)
		}
	}
	for _, id := range []string{foreign.Id, "00000000-0000-0000-0000-000000000000", "not-an-id", foreign.Name} {
		if o := ts.overview(t, "?project="+id); len(o.Projects)+len(o.Environments)+len(o.Services)+len(o.Databases) != 0 {
			t.Errorf("project %s = %+v, want nothing", id, o)
		}
	}
	ts.token = ""
	r := httptest.NewRecorder()
	ts.router.ServeHTTP(r, httptest.NewRequest("GET", "/overview", nil))
	if r.Code != http.StatusForbidden && r.Code != http.StatusUnauthorized {
		t.Errorf("without a login: %d", r.Code)
	}
}

func TestIntegrationAccountOverviewQueriesDontGrow(t *testing.T) {
	ts := newTestServer(t)
	ts.seedOverview(t)
	tracer := ts.trace(t, 4)
	for _, projects := range []int{1, 20} {
		for i := 1; i < projects; i++ {
			ts.addProject(t, ts.user, fmt.Sprintf("p%d", i))
		}
		tracer.take()
		if got := ts.overview(t, ""); len(got.Projects) != projects {
			t.Fatalf("%d projects, want %d", len(got.Projects), projects)
		}
		if got := tracer.take(); len(got) != 5 {
			t.Errorf("%d projects took %d queries, want 5:\n%s", projects, len(got), strings.Join(got, "\n"))
		}
	}
}

func TestIntegrationAccountOverviewEmpty(t *testing.T) {
	ts := newTestServer(t)
	if err := ts.store.DeleteProject(ts.user, ts.project.Id); err != nil {
		t.Fatal(err)
	}
	var parts map[string]json.RawMessage
	ts.call(t, "GET", "/overview", "", http.StatusOK, &parts)
	if len(parts) != 5 {
		t.Errorf("%d parts, want 5", len(parts))
	}
	for part, value := range parts {
		if string(value) != "[]" {
			t.Errorf("%s = %s, want []", part, value)
		}
	}
}

func TestIntegrationAccountOverviewFails(t *testing.T) {
	ts := newTestServer(t)
	tracer := ts.trace(t, 4)
	for query, message := range map[string]string{
		"from projects p":            "your projects",
		"e.name = 'production' desc": "your environments",
		servicesQuery:                "your services",
		githubServicesQuery:          "your services",
		databasesQuery:               "your databases",
	} {
		tracer.mu.Lock()
		tracer.fail = query
		tracer.mu.Unlock()
		if got := ts.call(t, "GET", "/overview", "", http.StatusInternalServerError, nil); !strings.Contains(got, message) {
			t.Errorf("%q fails: %s, want %q", query, got, message)
		}
	}
}

func TestIntegrationAccountOverviewWithSlowCluster(t *testing.T) {
	ts := newTestServer(t)
	const projects = 40
	for i := range projects {
		ts.addProject(t, ts.user, fmt.Sprintf("p%d", i))
	}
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
	overview := ts.overview(t, "")
	if took := time.Since(start); took > overviewStatusTimeout+2*time.Second {
		t.Errorf("took %s, want about %s", took, overviewStatusTimeout)
	}
	if len(overview.Services) != projects || len(overview.Databases) != projects {
		t.Fatalf("%d services and %d databases, want %d", len(overview.Services), len(overview.Databases), projects)
	}
	for _, db := range overview.Databases {
		if db.Status != kubernetes.DatabaseUnknown {
			t.Errorf("%s is %s, want unknown", db.Name, db.Status)
		}
	}
}

func TestIntegrationAccountOverviewAsksClusterOncePerNamespace(t *testing.T) {
	ts := newTestServer(t)
	ts.seedOverview(t)
	ts.addProject(t, ts.user, "second")
	ts.dyn.ClearActions()
	ts.overview(t, "")
	namespaces := map[string]int{}
	for _, action := range ts.dyn.Actions() {
		namespaces[action.GetNamespace()]++
	}
	if len(namespaces) != 3 || len(ts.dyn.Actions()) != 3 {
		t.Errorf("asked the cluster %v, want once in each of 3 namespaces", namespaces)
	}
}

package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/timmyjinks/tysoncloud/kubernetes"
	"github.com/timmyjinks/tysoncloud/store"
)

func TestIntegrationAllServices(t *testing.T) {
	ts := newTestServer(t)
	staging := ts.seedServices(t)
	preview, err := ts.store.EnsurePreviewEnvironment(ts.project.Id, 12)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.CreateService(ts.user, ts.project.Id, preview.Id, "web", "nginx", nil, 80, true); err != nil {
		t.Fatal(err)
	}
	second, production := ts.addProject(t, ts.user, "second")
	_, foreign := ts.addProject(t, "other_"+ts.suffix, "foreign")
	all := append(ts.expected(t, second), ts.expected(t, ts.project)...)

	for query, tt := range map[string]struct {
		count             int
		kind, environment string
	}{
		"":                                    {13, "", ""},
		"?kind=&environment=":                 {13, "", ""},
		"?kind=docker":                        {6, "docker", ""},
		"?kind=github":                        {2, "github", ""},
		"?kind=database":                      {5, "database", ""},
		"?environment=production":             {7, "", "production"},
		"?environment=staging":                {5, "", "staging"},
		"?environment=" + staging.Id:          {5, "", "staging"},
		"?environment=" + preview.Name:        {1, "", preview.Name},
		"?environment=production&kind=docker": {3, "docker", "production"},
		"?environment=staging&kind=github":    {1, "github", "staging"},
		"?environment=nope":                   {0, "", "nope"},
		"?environment=%27%20or%20true%20--":   {0, "", "nope"},
		"?environment=" + foreign.Id:          {0, "", "nope"},
		"?project=nope":                       {13, "", ""},
	} {
		got := []item{}
		ts.call(t, "GET", "/services"+query, "", http.StatusOK, &got)
		want := slices.DeleteFunc(slices.Clone(all), func(svc item) bool {
			return tt.kind != "" && svc["kind"] != tt.kind || tt.environment != "" && svc["environment_name"] != tt.environment
		})
		if len(got) != tt.count || !reflect.DeepEqual(got, want) {
			t.Errorf("/services%s has %d items, want %d:\n%v\nwant\n%v", query, len(got), tt.count, got, want)
		}
	}
	if got := ts.call(t, "GET", "/services?environment="+production.Id+"&kind=github", "", http.StatusOK, nil); got != "[]\n" {
		t.Errorf("no GitHub services = %q, want []", got)
	}
	for _, kind := range []string{"nope", "Docker", "docker,github", "services"} {
		ts.call(t, "GET", "/services?kind="+url.QueryEscape(kind), "", http.StatusBadRequest, nil)
	}
}

func TestIntegrationAllEnvironments(t *testing.T) {
	ts := newTestServer(t)
	ts.seedServices(t)
	if _, err := ts.store.EnsurePreviewEnvironment(ts.project.Id, 12); err != nil {
		t.Fatal(err)
	}
	second, _ := ts.addProject(t, ts.user, "second")
	ts.addProject(t, "other_"+ts.suffix, "foreign")

	want := []item{}
	for _, project := range []store.ProjectsTable{second, ts.project} {
		var environments []item
		ts.call(t, "GET", "/projects/"+project.Id+"/environments", "", http.StatusOK, &environments)
		for _, env := range environments {
			env["project_name"] = project.Name
			want = append(want, env)
		}
	}
	var got []item
	ts.call(t, "GET", "/environments", "", http.StatusOK, &got)
	if len(got) != 4 || !reflect.DeepEqual(got, want) {
		t.Errorf("environments = %v, want %v", got, want)
	}
}

func TestIntegrationAccountListsArePrivate(t *testing.T) {
	ts := newTestServer(t)
	if err := ts.store.DeleteProject(ts.user, ts.project.Id); err != nil {
		t.Fatal(err)
	}
	ts.addProject(t, "other_"+ts.suffix, "foreign")
	for _, path := range []string{"/services", "/environments"} {
		if got := ts.call(t, "GET", path, "", http.StatusOK, nil); got != "[]\n" {
			t.Errorf("%s = %s, want []", path, got)
		}
		rec := httptest.NewRecorder()
		ts.router.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s without a login: %d, want 403", path, rec.Code)
		}
	}
}

func TestIntegrationAccountListQueriesDontGrow(t *testing.T) {
	ts := newTestServer(t)
	ts.seedServices(t)
	tracer := ts.trace(t, 4)
	for _, projects := range []int{1, 20} {
		for i := 1; i < projects; i++ {
			ts.addProject(t, ts.user, fmt.Sprintf("p%d", i))
		}
		for path, want := range map[string]int{"/services": 4, "/services?kind=docker": 2, "/services?kind=github": 2, "/services?kind=database": 2, "/environments": 2} {
			tracer.take()
			ts.call(t, "GET", path, "", http.StatusOK, nil)
			if got := tracer.take(); len(got) != want {
				t.Errorf("%s with %d projects took %d queries, want %d:\n%s", path, projects, len(got), want, strings.Join(got, "\n"))
			}
		}
	}
}

func TestIntegrationAccountListsFail(t *testing.T) {
	ts := newTestServer(t)
	tracer := ts.trace(t, 4)
	for _, tt := range []struct{ path, query, message string }{
		{"/services", "as project_name", "Couldn't load your services."},
		{"/services", servicesQuery, "Couldn't load your services."},
		{"/services", githubServicesQuery, "Couldn't load your services."},
		{"/services", databasesQuery, "Couldn't load your services."},
		{"/environments", "as project_name", "Couldn't load your environments."},
		{"/environments", "count(*) as resources", "Couldn't load your environments."},
	} {
		tracer.mu.Lock()
		tracer.fail = tt.query
		tracer.mu.Unlock()
		if got := ts.call(t, "GET", tt.path, "", http.StatusInternalServerError, nil); !strings.Contains(got, tt.message) {
			t.Errorf("%s: %q fails: %s, want %q", tt.path, tt.query, got, tt.message)
		}
	}
}

func TestIntegrationAllServicesWithSlowCluster(t *testing.T) {
	ts := newTestServer(t)
	const projects = 40
	for i := range projects {
		ts.addProject(t, ts.user, fmt.Sprintf("p%d", i))
	}
	ts.hangCluster(t)

	start := time.Now()
	var services []item
	ts.call(t, "GET", "/services", "", http.StatusOK, &services)
	if took := time.Since(start); took > databaseStatusTimeout+2*time.Second {
		t.Errorf("took %s, want about %s", took, databaseStatusTimeout)
	}
	unknown := 0
	for _, svc := range services {
		if svc["kind"] == "database" && svc["status"] == kubernetes.DatabaseUnknown {
			unknown++
		}
	}
	if len(services) != 2*projects || unknown != projects {
		t.Errorf("%d services with %d unknown databases, want %d and %d", len(services), unknown, 2*projects, projects)
	}
}

func TestIntegrationAllServicesAskClusterOncePerNamespace(t *testing.T) {
	ts := newTestServer(t)
	ts.seedServices(t)
	ts.addProject(t, ts.user, "second")
	for path, want := range map[string]int{
		"/services": 3, "/services?kind=database": 3, "/services?environment=staging": 1,
		"/services?kind=docker": 0, "/services?kind=github": 0, "/services?environment=nope": 0, "/environments": 0,
	} {
		ts.dyn.ClearActions()
		ts.call(t, "GET", path, "", http.StatusOK, nil)
		namespaces := map[string]bool{}
		for _, action := range ts.dyn.Actions() {
			namespaces[action.GetNamespace()] = true
		}
		if len(namespaces) != want || len(ts.dyn.Actions()) != want {
			t.Errorf("%s asked the cluster %v, want once in each of %d namespaces", path, ts.dyn.Actions(), want)
		}
	}
}

package server

import (
	"context"
	"net/http"
	"sync"

	"github.com/clerk/clerk-sdk-go/v2"

	"github.com/timmyjinks/tysoncloud/kubernetes"
	"github.com/timmyjinks/tysoncloud/store"
)

const maxStatusReads = 16

func (app *Application) GetOverview(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}
	scope := store.OverviewScope{
		UserId:      claims.Subject,
		Project:     r.URL.Query().Get("project"),
		Environment: r.URL.Query().Get("environment"),
	}

	var (
		wg             sync.WaitGroup
		projects       []store.ProjectsTable
		environments   []store.EnvironmentsTable
		services       []store.ServicesTable
		githubServices []store.GithubServicesTable
		databases      []store.DatabasesTable
		responses      []DatabaseResponse

		projectsErr, environmentsErr, servicesErr, githubServicesErr, databasesErr error
	)
	wg.Go(func() { projects, projectsErr = app.Store.GetOverviewProjects(scope) })
	wg.Go(func() { environments, environmentsErr = app.Store.GetOverviewEnvironments(scope) })
	wg.Go(func() { services, servicesErr = app.Store.GetOverviewServices(scope) })
	wg.Go(func() { githubServices, githubServicesErr = app.Store.GetOverviewGithubServices(scope) })
	wg.Go(func() {
		if databases, databasesErr = app.Store.GetOverviewDatabases(scope); databasesErr != nil {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), overviewStatusTimeout)
		defer cancel()
		responses = app.databasesAcrossNamespaces(ctx, databases)
	})
	wg.Wait()

	for _, part := range []struct {
		message string
		err     error
	}{
		{"Couldn't load your projects.", projectsErr},
		{"Couldn't load your environments.", environmentsErr},
		{"Couldn't load your services.", servicesErr},
		{"Couldn't load your services.", githubServicesErr},
		{"Couldn't load your databases.", databasesErr},
	} {
		if part.err != nil {
			writeError(w, http.StatusInternalServerError, part.message, part.err)
			return
		}
	}

	resources := make(map[string]int, len(environments))
	for _, svc := range services {
		resources[svc.EnvironmentId]++
	}
	for _, svc := range githubServices {
		resources[svc.EnvironmentId]++
	}
	for _, db := range databases {
		resources[db.EnvironmentId]++
	}

	writeJSON(w, http.StatusOK, OverviewResponse{
		Projects:       ToProjectsResponse(projects),
		Environments:   toEnvironmentsResponse(environments, resources),
		Services:       ToServicesResponse(services),
		GithubServices: ToGithubServicesResponse(githubServices),
		Databases:      responses,
	})
}

func (app *Application) databasesAcrossNamespaces(ctx context.Context, databases []store.DatabasesTable) []DatabaseResponse {
	names := map[string][]string{}
	for _, db := range databases {
		names[db.Namespace] = append(names[db.Namespace], db.ResourceName)
	}

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		slots    = make(chan struct{}, maxStatusReads)
		statuses = make(map[string]map[string]kubernetes.DatabaseStatus, len(names))
	)
	for namespace, names := range names {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			found := app.Deploy.DatabaseStatuses(ctx, namespace, names)
			mu.Lock()
			defer mu.Unlock()
			statuses[namespace] = found
		})
	}
	wg.Wait()

	responses := ToDatabasesResponse(databases)
	for i, db := range databases {
		status := statuses[db.Namespace][db.ResourceName]
		responses[i].Status, responses[i].StatusReason = status.Status, status.Reason
	}
	return responses
}

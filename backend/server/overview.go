package server

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/timmyjinks/tysoncloud/store"
)

const overviewStatusTimeout = time.Second

func (app *Application) GetProjectOverview(w http.ResponseWriter, r *http.Request) {
	project, ok := ownedProject(r.Context())
	if !ok {
		writeError(w, http.StatusInternalServerError, msgServerError, nil)
		return
	}

	var (
		wg             sync.WaitGroup
		resources      map[string]int
		services       []store.ServicesTable
		githubServices []store.GithubServicesTable
		databases      []DatabaseResponse

		resourcesErr, servicesErr, githubServicesErr, databasesErr error
	)
	wg.Go(func() {
		resources, resourcesErr = app.Store.CountEnvironmentResources(project.Id)
	})
	environments, err := app.Store.GetEnvironments(project.Id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the project's environments.", err)
		return
	}
	environment, ok := findEnvironment(environments, r.URL.Query().Get("environment"))
	if !ok {
		writeError(w, http.StatusNotFound, msgEnvironmentNotFound, nil)
		return
	}

	wg.Go(func() {
		services, servicesErr = app.Store.GetServices(environment.Id)
	})
	wg.Go(func() {
		githubServices, githubServicesErr = app.Store.GetGithubServices(environment.Id)
	})
	wg.Go(func() {
		var rows []store.DatabasesTable
		if rows, databasesErr = app.Store.GetDatabases(environment.Id); databasesErr != nil {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), overviewStatusTimeout)
		defer cancel()
		databases = app.databasesWithStatus(ctx, environment.Namespace, rows)
	})
	wg.Wait()

	for _, part := range []struct {
		message string
		err     error
	}{
		{"Couldn't load the project's environments.", resourcesErr},
		{"Couldn't load the project's services.", servicesErr},
		{"Couldn't load the project's services.", githubServicesErr},
		{"Couldn't load the project's databases.", databasesErr},
	} {
		if part.err != nil {
			writeError(w, http.StatusInternalServerError, part.message, part.err)
			return
		}
	}

	writeJSON(w, http.StatusOK, ProjectOverviewResponse{
		Project:        toProjectResponse(project),
		Environments:   toEnvironmentsResponse(environments, resources),
		Services:       ToServicesResponse(services),
		GithubServices: ToGithubServicesResponse(githubServices),
		Databases:      databases,
	})
}

func findEnvironment(environments []store.EnvironmentsTable, id string) (store.EnvironmentsTable, bool) {
	i := slices.IndexFunc(environments, func(env store.EnvironmentsTable) bool {
		return env.Id == id || id == "" && env.IsProduction()
	})
	if i < 0 {
		return store.EnvironmentsTable{}, false
	}
	return environments[i], true
}

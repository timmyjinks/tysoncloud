package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/timmyjinks/tysoncloud/kubernetes"
	"github.com/timmyjinks/tysoncloud/store"
)

const (
	kindDocker   = "docker"
	kindGithub   = "github"
	kindDatabase = "database"

	includeEnvironments = "environments"
	includeServices     = "services"

	databaseStatusTimeout = time.Second
	maxStatusReads        = 16
)

type serviceLists struct {
	docker    []store.ServicesTable
	github    []store.GithubServicesTable
	databases []DatabaseResponse
}

func (app *Application) GetProject(w http.ResponseWriter, r *http.Request) {
	project, ok := ownedProject(r.Context())
	if !ok {
		writeError(w, http.StatusInternalServerError, msgServerError, nil)
		return
	}
	include := strings.FieldsFunc(r.URL.Query().Get("include"), func(c rune) bool { return c == ',' })
	for _, part := range include {
		if part != includeEnvironments && part != includeServices {
			writeError(w, http.StatusBadRequest, "A project can only include environments and services.", nil)
			return
		}
	}
	if len(include) == 0 {
		writeJSON(w, http.StatusOK, toProjectResponse(project))
		return
	}
	withEnvironments, withServices := slices.Contains(include, includeEnvironments), slices.Contains(include, includeServices)
	environment := r.URL.Query().Get("environment")

	var (
		wg           sync.WaitGroup
		environments []store.NamedEnvironment
		resources    map[string]int
		lists        serviceLists

		environmentsErr, resourcesErr, servicesErr error
	)
	wg.Go(func() { environments, environmentsErr = app.Store.ListEnvironments(project.UserId, project.Id) })
	if withEnvironments {
		wg.Go(func() { resources, resourcesErr = app.Store.CountEnvironmentResources(project.Id) })
	}
	if withServices {
		wg.Go(func() {
			lists, servicesErr = app.loadServices(r.Context(), store.ServiceScope{UserId: project.UserId, ProjectId: project.Id, Environment: environment})
		})
	}
	wg.Wait()

	if err := errors.Join(environmentsErr, resourcesErr); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the project's environments.", err)
		return
	}
	if environment != "" && !slices.ContainsFunc(environments, func(env store.NamedEnvironment) bool {
		return env.Id == environment || env.Name == environment
	}) {
		writeError(w, http.StatusNotFound, msgEnvironmentNotFound, nil)
		return
	}
	if servicesErr != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the project's services.", servicesErr)
		return
	}

	response := ProjectIncludeResponse{ProjectResponse: toProjectResponse(project)}
	if withEnvironments {
		response.Environments = make([]EnvironmentResponse, len(environments))
		for i, env := range environments {
			response.Environments[i] = toEnvironmentResponse(env.EnvironmentsTable, resources[env.Id])
		}
	}
	if withServices {
		response.Services = lists.in(environments)
	}
	writeJSON(w, http.StatusOK, response)
}

func (app *Application) loadServices(ctx context.Context, scope store.ServiceScope) (serviceLists, error) {
	var (
		wg    sync.WaitGroup
		lists serviceLists

		dockerErr, githubErr, databasesErr error
	)
	wg.Go(func() { lists.docker, dockerErr = app.Store.ListDockerServices(scope) })
	wg.Go(func() { lists.github, githubErr = app.Store.ListGithubServices(scope) })
	wg.Go(func() {
		databases, err := app.Store.ListDatabases(scope)
		if err != nil {
			databasesErr = err
			return
		}
		ctx, cancel := context.WithTimeout(ctx, databaseStatusTimeout)
		defer cancel()
		lists.databases = app.databasesWithStatus(ctx, databases)
	})
	wg.Wait()
	return lists, errors.Join(dockerErr, githubErr, databasesErr)
}

func (l serviceLists) in(environments []store.NamedEnvironment) []any {
	places := make(map[string]ServicePlace, len(environments))
	for _, env := range environments {
		places[env.Id] = ServicePlace{ProjectName: env.ProjectName, EnvironmentName: env.Name}
	}
	placeOf := func(kind, environmentId string) ServicePlace {
		place := places[environmentId]
		place.Kind = kind
		return place
	}

	found := make(map[string][]any, len(environments))
	for _, svc := range ToServicesResponse(l.docker) {
		found[svc.EnvironmentId] = append(found[svc.EnvironmentId], DockerServiceItem{placeOf(kindDocker, svc.EnvironmentId), svc})
	}
	for _, svc := range ToGithubServicesResponse(l.github) {
		found[svc.EnvironmentId] = append(found[svc.EnvironmentId], GithubServiceItem{placeOf(kindGithub, svc.EnvironmentId), svc})
	}
	for _, db := range l.databases {
		found[db.EnvironmentId] = append(found[db.EnvironmentId], DatabaseItem{placeOf(kindDatabase, db.EnvironmentId), db})
	}

	items := []any{}
	for _, env := range environments {
		items = append(items, found[env.Id]...)
	}
	return items
}

func (app *Application) databasesWithStatus(ctx context.Context, databases []store.DatabasesTable) []DatabaseResponse {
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

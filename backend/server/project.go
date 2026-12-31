package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/BurntSushi/toml"
	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/store"
	"github.com/timmyjinks/tysoncloud/util"
)

func (app *Application) GetProject(w http.ResponseWriter, r *http.Request) {
	project, ok := ownedProject(r.Context())
	if !ok {
		writeError(w, http.StatusInternalServerError, msgServerError, nil)
		return
	}

	includeEnvironments := false
	includeServices := false
	for _, include := range strings.Split(r.URL.Query().Get("include"), ",") {
		switch include {
		case "":
		case "environments":
			includeEnvironments = true
		case "services":
			includeServices = true
		default:
			writeError(w, http.StatusBadRequest, "A project can only include environments and services.", nil)
			return
		}
	}
	if !includeEnvironments && !includeServices {
		writeJSON(w, http.StatusOK, toProjectResponse(project))
		return
	}

	environment := r.URL.Query().Get("environment")

	var wg sync.WaitGroup
	var environments []store.EnvironmentsTable
	var counts map[string]int
	var services []store.ServicesTable
	var githubServices []store.GithubServicesTable
	var databases []store.DatabasesTable
	var environmentsErr, countsErr, servicesErr, githubServicesErr, databasesErr error

	wg.Go(func() {
		environments, environmentsErr = app.Store.GetEnvironments(project.Id)
	})
	if includeEnvironments {
		wg.Go(func() {
			counts, countsErr = app.Store.CountEnvironmentResources(project.Id)
		})
	}
	if includeServices {
		wg.Go(func() {
			services, servicesErr = app.Store.GetProjectServices(project.Id, environment)
		})
		wg.Go(func() {
			githubServices, githubServicesErr = app.Store.GetProjectGithubServices(project.Id, environment)
		})
		wg.Go(func() {
			databases, databasesErr = app.Store.GetProjectDatabases(project.Id, environment)
		})
	}
	wg.Wait()

	if err := errors.Join(environmentsErr, countsErr); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the project's environments.", err)
		return
	}
	if environment != "" {
		found := false
		for _, env := range environments {
			if env.Id == environment || env.Name == environment {
				found = true
			}
		}
		if !found {
			writeError(w, http.StatusNotFound, msgEnvironmentNotFound, nil)
			return
		}
	}
	if err := errors.Join(servicesErr, githubServicesErr, databasesErr); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the project's services.", err)
		return
	}

	response := ProjectIncludeResponse{ProjectResponse: toProjectResponse(project)}
	if includeEnvironments {
		response.Environments = []EnvironmentResponse{}
		for _, env := range environments {
			response.Environments = append(response.Environments, toEnvironmentResponse(env, counts[env.Id]))
		}
	}
	if includeServices {
		serviceResponses := ToServicesResponse(services)
		githubServiceResponses := ToGithubServicesResponse(githubServices)
		databaseResponses := app.databasesWithStatus(r.Context(), databases)

		response.Services = []any{}
		for _, env := range environments {
			response.Services = append(response.Services, toServiceItems(project.Name, env, serviceResponses, githubServiceResponses, databaseResponses)...)
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func toServiceItems(projectName string, env store.EnvironmentsTable, services []ServiceResponse, githubServices []GithubServiceResponse, databases []DatabaseResponse) []any {
	items := []any{}
	for _, service := range services {
		if service.EnvironmentId == env.Id {
			items = append(items, DockerServiceItem{Kind: "docker", ProjectName: projectName, EnvironmentName: env.Name, ServiceResponse: service})
		}
	}
	for _, service := range githubServices {
		if service.EnvironmentId == env.Id {
			items = append(items, GithubServiceItem{Kind: "github", ProjectName: projectName, EnvironmentName: env.Name, GithubServiceResponse: service})
		}
	}
	for _, database := range databases {
		if database.EnvironmentId == env.Id {
			items = append(items, DatabaseItem{Kind: "database", ProjectName: projectName, EnvironmentName: env.Name, DatabaseResponse: database})
		}
	}
	return items
}

func (app *Application) GetProjects(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	projects, err := app.Store.GetProjects(claims.Subject)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load your projects.", err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(ToProjectsResponse(projects)); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
		return
	}
}

func (app *Application) CreateProject(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	var project ProjectCreateRequest
	if err := json.NewDecoder(r.Body).Decode(&project); err != nil {
		writeError(w, http.StatusBadRequest, "That project request wasn't valid.", err)
		return
	}

	if project.Name == "" {
		writeError(w, http.StatusBadRequest, "Project name is required.", nil)
		return
	}

	existing, err := app.Store.GetProjects(claims.Subject)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't create the project.", err)
		return
	}
	maxProjects := app.Config.Server.MaxProjects
	if len(existing) >= maxProjects {
		writeError(w, http.StatusForbidden, fmt.Sprintf("You've reached the limit of %d projects. Delete one to create another.", maxProjects), nil)
		return
	}

	res, err := app.Store.CreateProject(claims.Subject, project.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't create the project.", err)
		return
	}

	production, err := app.Store.GetProductionEnvironment(res.Id)
	if err == nil {
		err = app.Deploy.CreateProject(r.Context(), production.Namespace)
	}
	if err != nil {
		if delErr := app.Store.DeleteProject(claims.Subject, res.Id); delErr != nil {
			slog.Error("failed to clean up project after infrastructure setup failed", "project_id", res.Id, "err", delErr)
		}
		writeError(w, http.StatusInternalServerError, "Your project was created, but we couldn't finish setting it up, so we removed it. Please try again.", err)
		return
	}

	w.WriteHeader(http.StatusCreated)
}

func (app *Application) UpdateProject(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}

	var project ProjectUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&project); err != nil {
		writeError(w, http.StatusBadRequest, "That project request wasn't valid.", err)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	if project.PreviewBaseEnvironmentId != nil && !app.setPreviewBase(w, projectId, *project.PreviewBaseEnvironmentId) {
		return
	}
	if project.Name == nil && project.PreviewBaseEnvironmentId != nil {
		return
	}
	if project.Name == nil || *project.Name == "" {
		writeError(w, http.StatusBadRequest, "Project name is required.", nil)
		return
	}

	if err := app.Store.UpdateProject(projectId, claims.Subject, *project.Name); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't save the project name.", err)
		return
	}
}

func (app *Application) DeleteProject(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	environments, err := app.Store.GetEnvironments(projectId)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't delete the project.", err)
		return
	}
	if err := app.Store.DeleteProject(claims.Subject, projectId); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't delete the project.", err)
		return
	}

	ctx := context.WithoutCancel(r.Context())
	for _, environment := range environments {
		if err := app.Deploy.DeleteProject(ctx, environment.Namespace); err != nil {
			slog.Error("failed to clean up project namespace", "project_id", projectId, "namespace", environment.Namespace, "err", err)
		}
	}

	w.WriteHeader(204)
}

func (app *Application) ConfigProject(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}

	var data ProjectConfigRequest

	err := json.NewDecoder(r.Body).Decode(&data)
	if err != nil {
		writeError(w, http.StatusBadRequest, "That config request wasn't valid.", err)
		return
	}
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}
	userId := claims.Subject

	var config Config

	if _, err := toml.Decode(data.Content, &config); err != nil {
		writeIssuesError(w, http.StatusBadRequest, "There's a problem with the TOML config.", []Issue{tomlParseIssue(err)}, err)
		return
	}

	if issues := ValidateToml(config); len(issues) > 0 {
		writeIssuesError(w, http.StatusBadRequest, "The config has some problems.", issues, nil)
		return
	}
	for _, service := range config.Services {
		if app.isInternalRegistryImage(service.Image) {
			writeError(w, http.StatusBadRequest, msgInternalRegistryImage, nil)
			return
		}
	}

	environment, ok := app.environmentForNew(w, projectId, data.EnvironmentId)
	if !ok {
		return
	}

	rb := newConfigRollback(projectId, userId)
	success := false
	defer func() {
		if !success {
			app.rollbackProjectConfig(rb)
		}
	}()

	for _, service := range config.Services {
		var domain *string
		if service.Domain != nil {
			label := util.NormalizeDomain(*service.Domain)
			domain = &label
		}
		res, err := app.Store.CreateService(userId, projectId, environment.Id, service.Name, service.Image, domain, int32(service.Port), isPublic(service.Public))
		if err != nil {
			switch {
			case domain != nil && isDomainTakenError(err):
				writeError(w, http.StatusConflict, fmt.Sprintf("The domain %q is already taken. Please choose a different one.", *domain), err)
			case isDuplicateKeyError(err):
				writeError(w, http.StatusConflict, fmt.Sprintf("A service named %q already exists. %s", service.Name, msgConfigOnlyCreates), err)
			default:
				writeError(w, http.StatusInternalServerError, "Couldn't create one of the services.", err)
			}
			return
		}
		rb.serviceTables = append(rb.serviceTables, res)
	}
	serviceTables := rb.serviceTables

	for _, database := range config.Databases {
		port, err := getPort(database.Engine)
		if err != nil {
			writeError(w, http.StatusBadRequest, "That database engine isn't supported. Supported engines: postgres.", nil)
			return
		}

		res, err := app.Store.CreateDatabase(userId, projectId, environment.Id, database.Name, database.Engine, port, int32(database.StorageGB))
		if err != nil {
			if isDuplicateKeyError(err) {
				writeError(w, http.StatusConflict, fmt.Sprintf("A database named %q already exists. %s", database.Name, msgConfigOnlyCreates), err)
				return
			}
			writeError(w, http.StatusInternalServerError, "Couldn't create one of the databases.", err)
			return
		}
		rb.databaseTables = append(rb.databaseTables, res)
	}
	databaseTables := rb.databaseTables

	services, databases := ToProjectData(serviceTables, databaseTables)

	for i, service := range services {
		env, _ := configEnv(config.Services[i].Env) // checked by ValidateToml
		service.Env = util.ParseEnv(env)
		// Marked first, so a half-finished deploy doesn't leave its secret behind.
		rb.deployedServices[i] = struct{}{}
		if err := app.Deploy.CreateService(r.Context(), service, app.serviceVisibility(serviceTables[i].Id)); err != nil {
			writeError(w, http.StatusInternalServerError, "Your services were created, but we couldn't start them. A refresh will show which ones are running.", err)
			return
		}
	}

	for i, service := range config.Services {
		if service.Volume == nil {
			continue
		}

		if _, err := app.Store.CreateVolume(serviceTables[i].Id, userId, service.Volume.MountPath, int32(service.Volume.StorageGB)); err != nil {
			writeError(w, http.StatusInternalServerError, "Couldn't attach one of the volumes.", err)
			return
		}
		rb.volumesCreated[i] = struct{}{}

		err := app.Deploy.AttachVolume(r.Context(), deploy.Service{
			Namespace: serviceTables[i].Namespace,
			Name:      serviceTables[i].ResourceName,
		}, deploy.Volume{
			MountPath: service.Volume.MountPath,
			StorageGB: int32(service.Volume.StorageGB),
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "We couldn't attach one of your volumes. A refresh will show its current status.", err)
			return
		}
		rb.volumesAttached[i] = struct{}{}
	}

	for j, database := range databases {
		if err := app.Deploy.CreateDatabase(r.Context(), database); err != nil {
			writeError(w, http.StatusInternalServerError, "Your databases were created, but we couldn't finish setting them up. A refresh will show their current status.", err)
			return
		}
		rb.deployedDatabases[j] = struct{}{}
	}

	success = true
	w.WriteHeader(http.StatusCreated)
}

func toProjectResponse(project store.ProjectsTable) ProjectResponse {
	return ProjectResponse{Id: project.Id, Name: project.Name, PreviewBaseEnvironmentId: project.PreviewBaseEnvironmentId}
}

func ToProjectsResponse(projectsTable []store.ProjectsTable) []ProjectResponse {
	var projects []ProjectResponse = []ProjectResponse{}
	for _, project := range projectsTable {
		projects = append(projects, toProjectResponse(project))
	}
	return projects
}

func ValidateToml(config Config) []Issue {
	var issues []Issue

	for i, service := range config.Services {
		if service.Name == "" {
			issues = append(issues, Issue{Message: fmt.Sprintf("Service #%d is missing a name.", i+1)})
		}
		if service.Name != "" && service.Image == "" {
			issues = append(issues, Issue{Message: fmt.Sprintf("Service %q is missing a Docker image.", service.Name)})
		}
		if service.Name != "" && service.Port < 1 {
			issues = append(issues, Issue{Message: fmt.Sprintf("Service %q has an invalid port (must be 1 or greater).", service.Name)})
		}
		if service.Domain != nil {
			if ok, _ := util.ValidateDomainLabel(util.NormalizeDomain(*service.Domain)); !ok {
				issues = append(issues, Issue{Message: fmt.Sprintf("Service %q has an invalid domain: use 1-63 lowercase letters, numbers and hyphens, or leave it out.", service.Name)})
			} else if !isPublic(service.Public) {
				issues = append(issues, Issue{Message: fmt.Sprintf("Service %q is private, so it can't have a domain.", service.Name)})
			}
		}
		if _, err := configEnv(service.Env); err != nil {
			issues = append(issues, Issue{Message: fmt.Sprintf("Service %q: %s", service.Name, err)})
		}
	}

	for i, database := range config.Databases {
		if database.Name == "" {
			issues = append(issues, Issue{Message: fmt.Sprintf("Database #%d is missing a name.", i+1)})
		}
		if database.Name != "" && database.Engine == "" {
			issues = append(issues, Issue{Message: fmt.Sprintf("Database %q is missing an engine.", database.Name)})
		}
		if database.Name != "" && database.StorageGB < 0 {
			issues = append(issues, Issue{Message: fmt.Sprintf("Database %q has an invalid storage_gb (must be 0 or greater).", database.Name)})
		}
	}

	return issues
}

const msgConfigOnlyCreates = "Applying a config here only creates, so nothing was changed. Use `tysoncloud config apply` to update what exists."

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// configEnv encodes a config's variables as KEY=value lines. "$${" stands for a
// literal "${". A bare "${" is a reference, which only the CLI can fill in.
func configEnv(env map[string]string) (string, error) {
	lines := make([]string, 0, len(env))
	for _, key := range slices.Sorted(maps.Keys(env)) {
		if !envKeyRe.MatchString(key) {
			return "", fmt.Errorf("%q isn't a variable name; use letters, digits and underscores.", key)
		}
		value := strings.Trim(env[key], "\r\n")
		if strings.Contains(strings.ReplaceAll(value, "$${", "\x00"), "${") {
			return "", fmt.Errorf("%s has a ${...} reference, which only `tysoncloud config apply` can fill in. Write $${ for a literal ${.", key)
		}
		// The API drops spaces after a value when it saves it.
		value = strings.TrimRightFunc(strings.ReplaceAll(value, "$${", "${"), unicode.IsSpace)
		if strings.Contains(value, "\n") {
			return "", fmt.Errorf("%s has a line break in it, which can't be stored.", key)
		}
		lines = append(lines, key+"="+value)
	}
	return strings.Join(lines, "\n"), nil
}

var tomlLineRe = regexp.MustCompile(`line (\d+)`)

func tomlParseIssue(err error) Issue {
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "toml: ")
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}

	issue := Issue{Message: msg}
	if m := tomlLineRe.FindStringSubmatch(err.Error()); m != nil {
		if line, parseErr := strconv.Atoi(m[1]); parseErr == nil {
			issue.Line = line
		}
	}
	return issue
}

func ToProjectData(services []store.ServicesTable, databases []store.DatabasesTable) ([]deploy.Service, []deploy.Database) {
	var servicesData []deploy.Service = []deploy.Service{}
	var databasesData []deploy.Database = []deploy.Database{}

	for _, service := range services {
		servicesData = append(servicesData, deploy.Service{
			Namespace: service.Namespace,
			Name:      service.ResourceName,
			Hostname:  service.PublicDomain,
			Image:     service.Image,
			Port:      int32(service.Port),
			Env:       map[string][]byte{},
		})
	}

	for _, database := range databases {
		databasesData = append(databasesData, deploy.Database{
			Namespace: database.Namespace,
			Name:      database.ResourceName,
			Engine:    database.Engine,
			StorageGB: int32(database.StorageGB),
		})
	}

	return servicesData, databasesData
}

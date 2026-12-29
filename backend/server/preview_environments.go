package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/store"
	"github.com/timmyjinks/tysoncloud/util"
)

// The preview_environments routes are the API from before previews were
// environments. They stay until no deployed frontend calls them.

func toPreviewEnvironmentResponse(env store.EnvironmentsTable) PreviewEnvironmentResponse {
	return PreviewEnvironmentResponse{
		Id:        env.Id,
		ProjectId: env.ProjectId,
		Name:      env.Name,
		Pr:        *env.Pr,
		Namespace: env.Namespace,
		CreatedAt: env.CreatedAt,
	}
}

func toPreviewEnvironmentServiceResponse(env store.EnvironmentsTable, res store.EnvironmentResource, vars map[string]string) PreviewEnvironmentServiceResponse {
	if vars == nil {
		vars = map[string]string{}
	}
	url, hostname := previewURL(res), ""
	if url != "" {
		hostname = res.PublicDomain
	}
	prURL := ""
	if res.RepoName != "" {
		prURL = "https://github.com/" + res.RepoName + "/pull/" + strconv.Itoa(*env.Pr)
	}
	return PreviewEnvironmentServiceResponse{
		Id:              res.Id,
		PreviewEnvId:    env.Id,
		EnvName:         env.Name,
		SourceType:      res.Type,
		SourceServiceId: res.Id,
		GithubServiceId: res.Id,
		ServiceName:     res.Name,
		RepoName:        res.RepoName,
		Engine:          res.Engine,
		Pr:              *env.Pr,
		PrURL:           prURL,
		Branch:          res.Branch,
		Public:          res.Public,
		Hostname:        hostname,
		URL:             url,
		Env:             vars,
		PreviewURL:      url,
		Port:            res.Port,
		Status:          res.Status,
		CreatedAt:       res.CreatedAt,
	}
}

func (app *Application) previewResourceEnv(ctx context.Context, res store.EnvironmentResource) map[string]string {
	name := res.ResourceName
	if res.Type == "database" {
		name += "-app"
	}
	vars, err := app.Deploy.GetServiceEnv(ctx, deploy.Service{Namespace: res.Namespace, Name: name})
	if err != nil {
		slog.Warn("preview: variables lookup failed", "type", res.Type, "id", res.Id, "err", err)
	}
	return vars
}

// previewFromRequest writes the error and returns false if the project has no
// such preview.
func (app *Application) previewFromRequest(w http.ResponseWriter, r *http.Request) (store.EnvironmentsTable, bool) {
	vars := mux.Vars(r)
	env, err := app.Store.GetEnvironment(vars["project_id"], vars["preview_environment_id"])
	if err != nil || !env.IsPreview() {
		writeError(w, http.StatusNotFound, "We couldn't find that preview environment.", err)
		return env, false
	}
	return env, true
}

func (app *Application) previewResourceFromRequest(w http.ResponseWriter, r *http.Request, env store.EnvironmentsTable) (store.EnvironmentResource, bool) {
	resources, err := app.Store.GetEnvironmentResources(env.Id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the preview environment.", err)
		return store.EnvironmentResource{}, false
	}
	for _, res := range resources {
		if res.Id == mux.Vars(r)["source_service_id"] {
			return res, true
		}
	}
	writeError(w, http.StatusNotFound, "We couldn't find that service in this preview environment.", nil)
	return store.EnvironmentResource{}, false
}

func (app *Application) GetProjectPreviewEnvironments(w http.ResponseWriter, r *http.Request) {
	envs, err := app.Store.GetEnvironments(mux.Vars(r)["project_id"])
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the preview environments.", err)
		return
	}
	out := []PreviewEnvironmentResponse{}
	for _, env := range envs {
		if env.IsPreview() {
			out = append(out, toPreviewEnvironmentResponse(env))
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(out); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
	}
}

func (app *Application) GetProjectPreviewEnvironment(w http.ResponseWriter, r *http.Request) {
	env, ok := app.previewFromRequest(w, r)
	if !ok {
		return
	}
	resources, err := app.Store.GetEnvironmentResources(env.Id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the preview environment.", err)
		return
	}
	services := make([]PreviewEnvironmentServiceResponse, 0, len(resources))
	for _, res := range resources {
		services = append(services, toPreviewEnvironmentServiceResponse(env, res, app.previewResourceEnv(r.Context(), res)))
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(PreviewEnvironmentServicesResponse{
		Id:        env.Id,
		ProjectId: env.ProjectId,
		Name:      env.Name,
		Pr:        *env.Pr,
		Namespace: env.Namespace,
		Services:  services,
		CreatedAt: env.CreatedAt,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
	}
}

func (app *Application) UpdatePreviewEnvironmentService(w http.ResponseWriter, r *http.Request) {
	env, ok := app.previewFromRequest(w, r)
	if !ok {
		return
	}
	var req PreviewEnvironmentServiceUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "That preview request wasn't valid.", err)
		return
	}
	res, ok := app.previewResourceFromRequest(w, r, env)
	if !ok {
		return
	}
	res, vars, ok := app.editPreviewResource(w, r, res, req.Env, req.Port)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(toPreviewEnvironmentServiceResponse(env, res, vars)); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
	}
}

// editPreviewResource changes the variables and port of a service in a preview,
// which are the only things that can be edited there. A nil argument stays as it
// is. It writes the error and returns false if the edit fails.
func (app *Application) editPreviewResource(w http.ResponseWriter, r *http.Request, res store.EnvironmentResource, env *string, port *int32) (store.EnvironmentResource, map[string]string, bool) {
	fail := func(status int, message string, err error) (store.EnvironmentResource, map[string]string, bool) {
		writeError(w, status, message, err)
		return res, nil, false
	}
	if res.Type == "database" {
		return fail(http.StatusBadRequest, "Databases can't be edited in preview environments.", nil)
	}
	if env == nil && port == nil {
		return fail(http.StatusBadRequest, "Nothing to update. Provide environment variables or a port.", nil)
	}
	if env != nil {
		if valid, err := util.ValidateEnv(*env); err != nil || !valid {
			return fail(http.StatusBadRequest, "Environment variables must be one KEY=value pair per line.", err)
		}
	}
	if port != nil && (*port <= 0 || *port > 65535) {
		return fail(http.StatusBadRequest, "Port must be between 1 and 65535.", nil)
	}

	ctx := r.Context()
	target := deploy.Service{Namespace: res.Namespace, Name: res.ResourceName, Hostname: res.PublicDomain}
	image, err := app.Deploy.DeployedImage(ctx, target)
	if err != nil {
		return fail(http.StatusInternalServerError, "Couldn't load the preview's current configuration.", err)
	}
	if image == "" {
		return fail(http.StatusConflict, "This preview hasn't been deployed yet. Wait for its build to finish, then try again.", nil)
	}
	current, err := app.Deploy.GetServiceEnv(ctx, target)
	if err != nil {
		return fail(http.StatusInternalServerError, "Couldn't load the preview's current configuration.", err)
	}
	if env != nil {
		current = map[string]string{}
		for k, v := range util.ParseEnv(*env) {
			current[k] = string(v)
		}
	}
	delete(current, util.PreviewURLKey)
	if url := previewURL(res); url != "" {
		current[util.PreviewURLKey] = url
	}

	if port != nil && *port != res.Port {
		if res.Type == "service" {
			_, err = app.Store.UpdateServicePortById(res.Id, *port)
		} else {
			_, err = app.Store.UpdateGithubServicePortById(res.Id, *port)
		}
		if err != nil {
			return fail(http.StatusInternalServerError, "Couldn't save the preview's port.", err)
		}
		res.Port = *port
	}
	app.setResourceStatus(res.Type, res.Id, "pending")
	res.Status = "pending"
	target.Port, target.Image, target.Env = res.Port, image, envBytes(current)
	if err := app.Deploy.CreateService(ctx, target, app.visibility(res.Type, res.Id)); err != nil {
		app.setResourceStatus(res.Type, res.Id, "failed")
		return fail(http.StatusInternalServerError, "We saved your changes, but couldn't restart the preview. A refresh will show its current status.", err)
	}
	return res, current, true
}

// changesPreview reports whether an edit asks for a different domain or
// visibility than the preview has.
func changesPreview(res store.EnvironmentResource, domain *string, public *bool) bool {
	if public != nil && *public != res.Public {
		return true
	}
	return domain != nil && *domain != "" && util.NormalizeDomain(*domain) != util.NormalizeDomain(res.PublicDomain)
}

func (app *Application) DeletePreviewEnvironmentService(w http.ResponseWriter, r *http.Request) {
	env, ok := app.previewFromRequest(w, r)
	if !ok {
		return
	}
	res, ok := app.previewResourceFromRequest(w, r, env)
	if !ok {
		return
	}
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}
	if err := app.deleteResource(r.Context(), claims.Subject, res); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't delete the preview service.", err)
		return
	}
	if left, err := app.Store.GetEnvironmentResources(env.Id); err == nil && len(left) == 0 {
		if err := app.deleteEnvironment(context.WithoutCancel(r.Context()), env); err != nil {
			slog.Warn("preview: empty environment cleanup failed", "environment_id", env.Id, "err", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteResource deletes the row and then what runs in the cluster. If only the
// second part fails it is logged, since there is nothing left to retry with.
func (app *Application) deleteResource(ctx context.Context, userId string, res store.EnvironmentResource) error {
	var err error
	switch res.Type {
	case "service":
		err = app.Store.DeleteService(res.Id, userId)
	case "github_service":
		err = app.Store.DeleteGithubService(res.Id, userId)
	default:
		err = app.Store.DeleteDatabase(res.Id, userId)
	}
	if err != nil {
		return err
	}
	if res.Type == "database" {
		err = app.Deploy.DeleteDatabase(ctx, deploy.Database{Namespace: res.Namespace, Name: res.ResourceName, Engine: res.Engine})
	} else {
		err = app.Deploy.DeleteService(ctx, deploy.Service{Namespace: res.Namespace, Name: res.ResourceName})
	}
	if err != nil {
		slog.Error("failed to clean up infrastructure", "type", res.Type, "id", res.Id, "namespace", res.Namespace, "err", err)
	}
	return nil
}

// GetPreviewEnvironmentServiceLogs is a websocket, so it checks the token and
// the project's owner itself.
func (app *Application) GetPreviewEnvironmentServiceLogs(w http.ResponseWriter, r *http.Request) {
	token := wsSessionToken(r)
	if token == "" {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}
	claims, err := app.verifyToken(r.Context(), token)
	if err != nil {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, err)
		return
	}
	if _, err := app.Store.GetProject(mux.Vars(r)["project_id"], claims.Subject); err != nil {
		writeError(w, http.StatusNotFound, "We couldn't find that project.", err)
		return
	}
	env, ok := app.previewFromRequest(w, r)
	if !ok {
		return
	}
	res, ok := app.previewResourceFromRequest(w, r, env)
	if !ok {
		return
	}
	if res.Type == "database" {
		writeError(w, http.StatusBadRequest, "Databases don't have log streams.", nil)
		return
	}
	app.streamServiceLogs(w, r, res, "service="+res.Name+" pr="+strconv.Itoa(*env.Pr))
}

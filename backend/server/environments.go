package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
	"github.com/timmyjinks/tysoncloud/store"
	"github.com/timmyjinks/tysoncloud/util"
)

const (
	msgEnvironmentNotFound = "We couldn't find that environment."
	msgPreviewIsReadOnly   = "Preview environments follow their pull request, so nothing can be added to them."
	msgPreviewEdit         = "In a preview environment, only environment variables and the port can be changed."
)

var (
	environmentNameRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,30}[a-z0-9])?$`)
	previewNameRe     = regexp.MustCompile(`^pr-[0-9]+$`)
)

type EnvironmentResponse struct {
	Id        string    `json:"id"`
	ProjectId string    `json:"project_id"`
	Name      string    `json:"name"`
	Namespace string    `json:"namespace"`
	Pr        *int      `json:"pr,omitempty"`
	Resources int       `json:"resources"`
	CreatedAt time.Time `json:"created_at"`
}

type EnvironmentCreateRequest struct {
	Name string `json:"name"`
	// CopyFrom is the id of the environment to copy, or empty to start with
	// nothing.
	CopyFrom string `json:"copy_from"`
	// Branches overrides the branch that copied GitHub services deploy, by the id
	// of the service in CopyFrom.
	Branches map[string]string `json:"branches"`
}

type EnvironmentUpdateRequest struct {
	Name string `json:"name"`
}

func toEnvironmentResponse(env store.EnvironmentsTable, resources int) EnvironmentResponse {
	return EnvironmentResponse{
		Id:        env.Id,
		ProjectId: env.ProjectId,
		Name:      env.Name,
		Namespace: env.Namespace,
		Pr:        env.Pr,
		Resources: resources,
		CreatedAt: env.CreatedAt,
	}
}

// environmentNameProblem returns what is wrong with a name, or "".
func environmentNameProblem(name string) string {
	switch {
	case !environmentNameRe.MatchString(name):
		return "Environment names are 1-32 lowercase letters, numbers and hyphens, and can't start or end with a hyphen."
	case name == store.ProductionEnvironment, previewNameRe.MatchString(name):
		return fmt.Sprintf("The name %q is reserved. Please choose a different one.", name)
	}
	return ""
}

// environmentOrProduction finds an environment of the project, or production if
// id is empty: clients from before environments don't send one. It writes the
// error and returns false if there is no such environment.
func (app *Application) environmentOrProduction(w http.ResponseWriter, projectId, id string) (store.EnvironmentsTable, bool) {
	var env store.EnvironmentsTable
	var err error
	if id == "" {
		env, err = app.Store.GetProductionEnvironment(projectId)
	} else {
		env, err = app.Store.GetEnvironment(projectId, id)
	}
	if err != nil {
		writeError(w, http.StatusNotFound, msgEnvironmentNotFound, err)
		return env, false
	}
	return env, true
}

// environmentForNew is environmentOrProduction for something that is about to be
// created there.
func (app *Application) environmentForNew(w http.ResponseWriter, projectId, id string) (store.EnvironmentsTable, bool) {
	env, ok := app.environmentOrProduction(w, projectId, id)
	if ok && env.IsPreview() {
		writeError(w, http.StatusBadRequest, msgPreviewIsReadOnly, nil)
		return env, false
	}
	return env, ok
}

// inPreview reports whether a resource is in a preview. It writes the error and
// returns false for ok if that can't be read.
func (app *Application) inPreview(w http.ResponseWriter, res store.EnvironmentResource) (preview, ok bool) {
	env, err := app.Store.GetEnvironment(res.ProjectId, res.EnvironmentId)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the environment.", err)
		return false, false
	}
	return env.IsPreview(), true
}

func (app *Application) GetEnvironments(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	envs, err := app.Store.GetEnvironments(projectId)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the project's environments.", err)
		return
	}
	counts, err := app.Store.CountEnvironmentResources(projectId)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the project's environments.", err)
		return
	}
	out := make([]EnvironmentResponse, 0, len(envs))
	for _, env := range envs {
		out = append(out, toEnvironmentResponse(env, counts[env.Id]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (app *Application) GetAllEnvironments(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	var wg sync.WaitGroup
	var environments []store.UserEnvironmentsTable
	var counts map[string]int
	var environmentsErr, countsErr error

	wg.Go(func() {
		environments, environmentsErr = app.Store.GetUserEnvironments(claims.Subject)
	})
	wg.Go(func() {
		counts, countsErr = app.Store.CountUserEnvironmentResources(claims.Subject)
	})
	wg.Wait()

	if err := errors.Join(environmentsErr, countsErr); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load your environments.", err)
		return
	}

	out := make([]EnvironmentItem, 0, len(environments))
	for _, env := range environments {
		out = append(out, EnvironmentItem{
			EnvironmentResponse: toEnvironmentResponse(env.EnvironmentsTable, counts[env.Id]),
			ProjectName:         env.ProjectName,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (app *Application) GetEnvironment(w http.ResponseWriter, r *http.Request) {
	env, ok := app.environmentOrProduction(w, mux.Vars(r)["project_id"], mux.Vars(r)["environment_id"])
	if !ok {
		return
	}
	counts, err := app.Store.CountEnvironmentResources(env.ProjectId)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the environment.", err)
		return
	}
	writeJSON(w, http.StatusOK, toEnvironmentResponse(env, counts[env.Id]))
}

func (app *Application) CreateEnvironment(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}
	userId := claims.Subject

	var req EnvironmentCreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "That environment request wasn't valid.", err)
		return
	}
	if problem := environmentNameProblem(req.Name); problem != "" {
		writeError(w, http.StatusBadRequest, problem, nil)
		return
	}

	existing, err := app.Store.GetEnvironments(projectId)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't create the environment.", err)
		return
	}
	custom := 0
	for _, env := range existing {
		if !env.IsProduction() && !env.IsPreview() {
			custom++
		}
	}
	if limit := app.Config.Server.MaxEnvironments; custom >= limit {
		writeError(w, http.StatusForbidden, fmt.Sprintf("You've reached the limit of %d environments besides production. Delete one to create another.", limit), nil)
		return
	}

	var from store.EnvironmentsTable
	var installationId int64
	branches := map[string]string{}
	if req.CopyFrom != "" {
		if from, ok = app.environmentOrProduction(w, projectId, req.CopyFrom); !ok {
			return
		}
		if from.IsPreview() {
			writeError(w, http.StatusBadRequest, "Preview environments can't be copied. Copy the environment they start from instead.", nil)
			return
		}
		if installationId, ok = app.checkCopyable(w, userId, from, req.Branches, branches); !ok {
			return
		}
	}

	env, err := app.Store.CreateEnvironment(projectId, req.Name)
	if err != nil {
		if isDuplicateKeyError(err) {
			writeError(w, http.StatusConflict, fmt.Sprintf("This project already has an environment named %q.", req.Name), err)
			return
		}
		writeError(w, http.StatusInternalServerError, "Couldn't create the environment.", err)
		return
	}
	undo := func() {
		if err := app.deleteEnvironment(context.WithoutCancel(r.Context()), env); err != nil {
			slog.Error("failed to clean up an environment that couldn't be created", "environment_id", env.Id, "err", err)
		}
	}
	if err := app.Deploy.CreateProject(r.Context(), env.Namespace); err != nil {
		undo()
		writeError(w, http.StatusInternalServerError, "We couldn't finish setting up the environment, so we removed it. Please try again.", err)
		return
	}

	resources := 0
	if req.CopyFrom != "" {
		copied, err := app.copyRows(userId, from, env, branches)
		if err != nil {
			undo()
			writeError(w, http.StatusInternalServerError, "We couldn't copy everything, so we removed the new environment. Please try again.", err)
			return
		}
		resources = len(copied.services) + len(copied.github) + len(copied.databases)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			app.deployEnvironmentCopy(ctx, userId, copied, installationId)
		}()
	}
	writeJSON(w, http.StatusCreated, toEnvironmentResponse(env, resources))
}

// checkCopyable checks what could make copying GitHub services fail, and puts
// the requested branches in branches. It writes the error and returns false if
// something is wrong.
func (app *Application) checkCopyable(w http.ResponseWriter, userId string, from store.EnvironmentsTable, requested, branches map[string]string) (int64, bool) {
	services, err := app.Store.GetGithubServices(from.Id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the environment to copy.", err)
		return 0, false
	}
	known := map[string]bool{}
	for _, svc := range services {
		known[svc.Id] = true
		if svc.GithubConnectionId == "" {
			writeError(w, http.StatusConflict, fmt.Sprintf("%q lost its GitHub connection. Reconnect GitHub, then try again.", svc.Name), nil)
			return 0, false
		}
	}
	for id, branch := range requested {
		if !known[id] {
			writeError(w, http.StatusBadRequest, "One of the branches is for a service that isn't in the environment to copy.", nil)
			return 0, false
		}
		if strings.TrimSpace(branch) == "" {
			continue
		}
		sanitized, err := util.SanitizeBranch(branch)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error(), err)
			return 0, false
		}
		branches[id] = sanitized
	}
	if len(services) == 0 {
		return 0, true
	}
	connection, err := app.Store.GetGithubConnection(userId)
	if err != nil {
		writeError(w, http.StatusNotFound, "No GitHub connection found. Please install the GitHub App first.", err)
		return 0, false
	}
	return connection.InstallationId, true
}

func (app *Application) UpdateEnvironment(w http.ResponseWriter, r *http.Request) {
	env, ok := app.environmentOrProduction(w, mux.Vars(r)["project_id"], mux.Vars(r)["environment_id"])
	if !ok {
		return
	}
	if env.IsProduction() || env.IsPreview() {
		writeError(w, http.StatusBadRequest, "Production and preview environments can't be renamed.", nil)
		return
	}
	var req EnvironmentUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "That environment request wasn't valid.", err)
		return
	}
	if problem := environmentNameProblem(req.Name); problem != "" {
		writeError(w, http.StatusBadRequest, problem, nil)
		return
	}
	renamed, err := app.Store.RenameEnvironment(env.ProjectId, env.Id, req.Name)
	if err != nil {
		if isDuplicateKeyError(err) {
			writeError(w, http.StatusConflict, fmt.Sprintf("This project already has an environment named %q.", req.Name), err)
			return
		}
		writeError(w, http.StatusInternalServerError, "Couldn't rename the environment.", err)
		return
	}
	counts, err := app.Store.CountEnvironmentResources(env.ProjectId)
	if err != nil {
		slog.Warn("count environment resources", "environment_id", env.Id, "err", err)
	}
	writeJSON(w, http.StatusOK, toEnvironmentResponse(renamed, counts[env.Id]))
}

func (app *Application) DeleteEnvironment(w http.ResponseWriter, r *http.Request) {
	env, ok := app.environmentOrProduction(w, mux.Vars(r)["project_id"], mux.Vars(r)["environment_id"])
	if !ok {
		return
	}
	if env.IsProduction() {
		writeError(w, http.StatusBadRequest, "Production can only be deleted together with its project.", nil)
		return
	}
	if err := app.deleteEnvironment(context.WithoutCancel(r.Context()), env); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't delete the environment.", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setPreviewBase chooses the environment that the project's previews copy. It
// writes the error and returns false if that fails.
func (app *Application) setPreviewBase(w http.ResponseWriter, projectId, environmentId string) bool {
	env, ok := app.environmentOrProduction(w, projectId, environmentId)
	if !ok {
		return false
	}
	if env.IsPreview() {
		writeError(w, http.StatusBadRequest, "Previews can't start from another preview.", nil)
		return false
	}
	if err := app.Store.SetPreviewBase(projectId, env); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't save which environment previews copy.", err)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("write response", "err", err)
	}
}

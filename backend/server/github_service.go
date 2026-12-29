package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/store"
	"github.com/timmyjinks/tysoncloud/util"
)

func (app *Application) GithubRepos(w http.ResponseWriter, r *http.Request) {
	installationId := mux.Vars(r)["installation_id"]
	if installationId == "" {
		writeError(w, http.StatusBadRequest, "An installation ID is required.", nil)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	conn, err := app.Store.GetGithubConnectionByInstallationId(installationId)
	if err != nil {
		writeError(w, http.StatusNotFound, "We couldn't find that GitHub installation.", err)
		return
	}
	if conn.UserId != claims.Subject {
		writeError(w, http.StatusForbidden, "You don't have access to that installation.", nil)
		return
	}

	token, err := app.Github.GetInstallationToken(r.Context(), installationId)
	if err != nil {
		slog.Error("GetInstallationToken failed", "installation_id", installationId, "err", err)
		writeError(w, http.StatusInternalServerError, "GitHub installation token not configured.", err)
		return
	}
	if token == "" {
		slog.Error("GetInstallationToken empty", "installation_id", installationId)
		writeError(w, http.StatusInternalServerError, "GitHub App not configured.", nil)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), "GET", "https://api.github.com/installation/repositories", nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Error("GitHub repos request failed", "installation_id", installationId, "err", err)
		writeError(w, http.StatusBadGateway, "Couldn't reach GitHub.", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		body, _ := io.ReadAll(resp.Body)
		slog.Error("GitHub Bad credentials", "installation_id", installationId, "app_id", app.Config.Github.AppID, "status", resp.StatusCode, "body", string(body))
		writeError(w, http.StatusBadGateway, "GitHub rejected our credentials for this installation. Please try again later.", nil)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		slog.Error("failed to proxy github repos response", "err", err)
	}
}

func (app *Application) GetGithubService(w http.ResponseWriter, r *http.Request) {
	githubServiceId := mux.Vars(r)["github_service_id"]
	if githubServiceId == "" {
		writeError(w, http.StatusBadRequest, "A service ID is required.", nil)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	svc, err := app.Store.GetGithubService(githubServiceId, claims.Subject)
	if err != nil {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}

	env, err := app.Deploy.GetServiceEnv(r.Context(), deploy.Service{
		Namespace: svc.Namespace,
		Name:      svc.ResourceName,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the service's environment variables.", err)
		return
	}

	branch := strings.TrimSpace(svc.Branch)
	if branch == "" {
		branch = "main"
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(GithubServiceResponse{
		Id:             svc.Id,
		ProjectId:      svc.ProjectId,
		Name:           svc.Name,
		Repo:           svc.RepoName,
		RepoId:         svc.RepoId,
		RootDir:        svc.RootDir,
		Branch:         branch,
		Port:           svc.Port,
		Status:         svc.Status,
		PublicDomain:   svc.PublicDomain,
		InternalDomain: svc.PrivateDomain,
		Public:         svc.Public,
		Env:            env,
		CreatedAt:      svc.CreatedAt,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
		return
	}
}

func (app *Application) GetGithubServices(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}

	production, err := app.Store.GetProductionEnvironment(projectId)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the project's services.", err)
		return
	}
	services, err := app.Store.GetGithubServices(production.Id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the project's services.", err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(ToGithubServicesResponse(services)); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
		return
	}
}

func (app *Application) CreateGithubService(w http.ResponseWriter, r *http.Request) {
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
	userId := claims.Subject

	var req GithubServiceCreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "That service request wasn't valid.", err)
		return
	}

	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "Service name is required.", nil)
		return
	}
	if req.Repo == "" {
		writeError(w, http.StatusBadRequest, "Repository is required.", nil)
		return
	}
	if req.RepoId == 0 {
		writeError(w, http.StatusBadRequest, "Repository ID is required.", nil)
		return
	}
	if req.Port <= 0 || req.Port > 65535 {
		writeError(w, http.StatusBadRequest, "Port must be between 1 and 65535.", nil)
		return
	}
	if ok, err := util.ValidateEnv(req.Env); err != nil || !ok {
		writeError(w, http.StatusBadRequest, "Environment variables must be one KEY=value pair per line.", err)
		return
	}
	if req.Domain != nil {
		normalized := util.NormalizeDomain(*req.Domain)
		if normalized == "" {
			req.Domain = nil
		} else {
			if ok, _ := util.ValidateDomainLabel(normalized); !ok {
				writeError(w, http.StatusBadRequest, "Custom domain must be 1-63 characters, lowercase letters, numbers, and hyphens only, and cannot start or end with a hyphen.", nil)
				return
			}
			req.Domain = &normalized
		}
	}

	sanitizedRootDir, err := util.SanitizeRootDir(req.RootDir)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), err)
		return
	}

	branch := strings.TrimSpace(req.Branch)
	if branch == "" {
		branch = "main"
	}
	sanitizedBranch, err := util.SanitizeBranch(branch)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), err)
		return
	}

	connection, err := app.Store.GetGithubConnection(userId)
	if err != nil {
		writeError(w, http.StatusNotFound, "No GitHub connection found. Please install the GitHub App first.", err)
		return
	}

	domainRequested := req.Domain != nil

	res, err := app.Store.CreateGithubService(userId, projectId, "", req.Name, connection.Id, req.Repo, req.RepoId, sanitizedRootDir, sanitizedBranch, req.Domain, req.Port, isPublic(req.Public))
	if err != nil {
		if domainRequested && isDomainTakenError(err) {
			writeError(w, http.StatusConflict, "That domain is already taken. Please choose a different one.", err)
			return
		}
		if domainRequested && isDomainValidationError(err) {
			writeError(w, http.StatusBadRequest, domainValidationMessage(err), err)
			return
		}
		if isDuplicateKeyError(err) {
			writeError(w, http.StatusConflict, "That name is already taken. Please choose a different one.", err)
			return
		}
		writeError(w, http.StatusInternalServerError, "Couldn't create the service.", err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(GithubServiceResponse{
		Id:             res.Id,
		ProjectId:      res.ProjectId,
		Name:           res.Name,
		Repo:           res.RepoName,
		RepoId:         res.RepoId,
		RootDir:        res.RootDir,
		Branch:         sanitizedBranch,
		Port:           res.Port,
		Status:         res.Status,
		PublicDomain:   res.PublicDomain,
		InternalDomain: res.PrivateDomain,
		Public:         res.Public,
		CreatedAt:      res.CreatedAt,
	})

	go app.buildGithubServiceFromGit(res, connection.InstallationId, sanitizedBranch, util.ParseEnv(req.Env))
}

func (app *Application) UpdateGithubService(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}
	githubServiceId := mux.Vars(r)["github_service_id"]
	if githubServiceId == "" {
		writeError(w, http.StatusBadRequest, "A service ID is required.", nil)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	var req GithubServiceUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "That service request wasn't valid.", err)
		return
	}

	if req.Name == nil || *req.Name == "" {
		writeError(w, http.StatusBadRequest, "Service name is required.", nil)
		return
	}
	if req.Port == nil || *req.Port <= 0 || *req.Port > 65535 {
		writeError(w, http.StatusBadRequest, "Port must be between 1 and 65535.", nil)
		return
	}
	if req.Env != nil {
		if ok, err := util.ValidateEnv(*req.Env); err != nil || !ok {
			writeError(w, http.StatusBadRequest, "Environment variables must be one KEY=value pair per line.", err)
			return
		}
	}
	if req.Domain != nil {
		normalized := util.NormalizeDomain(*req.Domain)
		if normalized == "" {
			req.Domain = nil
		} else {
			if ok, _ := util.ValidateDomainLabel(normalized); !ok {
				writeError(w, http.StatusBadRequest, "Custom domain must be 1-63 characters, lowercase letters, numbers, and hyphens only, and cannot start or end with a hyphen.", nil)
				return
			}
			req.Domain = &normalized
		}
	}
	var sanitizedBranch *string
	if req.Branch != nil {
		trimmed := strings.TrimSpace(*req.Branch)
		if trimmed == "" {
			writeError(w, http.StatusBadRequest, "Branch is required.", nil)
			return
		}
		sb, err := util.SanitizeBranch(trimmed)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error(), err)
			return
		}
		sanitizedBranch = &sb
	}

	userId := claims.Subject
	domainRequested := req.Domain != nil

	existing, err := app.Store.GetGithubService(githubServiceId, userId)
	if err != nil {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}
	oldBranch := existing.Branch
	if strings.TrimSpace(oldBranch) == "" {
		oldBranch = "main"
	}

	res, err := app.Store.UpdateGithubService(githubServiceId, userId, *req.Name, req.Domain, *req.Port, sanitizedBranch, req.Public)
	if err != nil {
		if domainRequested && isDomainTakenError(err) {
			writeError(w, http.StatusConflict, "That domain is already taken. Please choose a different one.", err)
			return
		}
		if domainRequested && isDomainValidationError(err) {
			writeError(w, http.StatusBadRequest, domainValidationMessage(err), err)
			return
		}
		if isDuplicateKeyError(err) {
			writeError(w, http.StatusConflict, "That name is already taken. Please choose a different one.", err)
			return
		}
		writeError(w, http.StatusInternalServerError, "Couldn't save the service.", err)
		return
	}

	if req.Public != nil {
		if err := app.switchVisibility(r.Context(), "github_service", deploy.Service{
			Namespace: res.Namespace,
			Name:      res.ResourceName,
			Hostname:  res.PublicDomain,
			Port:      res.Port,
		}, res.Id, res.EnvironmentId, existing.Name, res.Public); err != nil {
			writeError(w, http.StatusInternalServerError, msgVisibilityNotApplied, err)
			return
		}
	}

	envStr := ""
	if req.Env != nil {
		envStr = *req.Env
	}

	newBranch := oldBranch
	if sanitizedBranch != nil {
		newBranch = *sanitizedBranch
	}
	if res.Branch != "" {
		newBranch = res.Branch
	}

	if sanitizedBranch != nil && *sanitizedBranch != oldBranch {
		connection, connErr := app.Store.GetGithubConnection(userId)
		if connErr != nil {
			writeError(w, http.StatusInternalServerError, "We saved your changes, but couldn't rebuild from the new branch. Use Redeploy to retry.", connErr)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(GithubServiceResponse{
			Id:             res.Id,
			ProjectId:      res.ProjectId,
			Name:           res.Name,
			Repo:           res.RepoName,
			RepoId:         res.RepoId,
			RootDir:        res.RootDir,
			Branch:         newBranch,
			Port:           res.Port,
			Status:         res.Status,
			PublicDomain:   res.PublicDomain,
			InternalDomain: res.PrivateDomain,
			Public:         res.Public,
			CreatedAt:      res.CreatedAt,
		})

		var env map[string][]byte
		if strings.TrimSpace(envStr) != "" {
			env = util.ParseEnv(envStr)
		}
		go app.buildGithubServiceFromGit(res, connection.InstallationId, newBranch, env)
		return
	}

	deployed := deploy.Service{
		Namespace: res.Namespace,
		Name:      res.ResourceName,
		Hostname:  res.PublicDomain,
		Env:       util.ParseEnv(envStr),
		Port:      *req.Port,
	}
	renamed := existing.Name != res.Name || existing.PublicDomain != res.PublicDomain || existing.Public != res.Public
	if renamed && app.keepsRunning(r.Context(), existing.Status, deployed) {
		if err := app.Deploy.SyncRoute(r.Context(), deployed, app.githubServiceVisibility(res.Id)); err != nil {
			writeError(w, http.StatusInternalServerError, msgDomainNotApplied, err)
			return
		}
	} else {
		image, err := app.Deploy.DeployedImage(r.Context(), deployed)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "We saved your changes, but couldn't restart your service. A refresh will show its current status.", err)
			return
		}
		if image == "" {
			image = app.Github.RegistryTag(app.Github.RegistryURL(), res.ResourceName, "latest")
		}
		deployed.Image = image
		if _, statusErr := app.Store.UpdateGithubServiceStatus(res.Id, userId, "pending"); statusErr != nil {
			slog.Warn("failed to mark github service pending", "service_id", res.Id, "err", statusErr)
		}
		if err := app.Deploy.CreateService(r.Context(), deployed, app.githubServiceVisibility(res.Id)); err != nil {
			if _, statusErr := app.Store.UpdateGithubServiceStatus(res.Id, userId, "failed"); statusErr != nil {
				slog.Error("failed to mark github service failed after deploy error", "service_id", res.Id, "err", statusErr)
			}
			writeError(w, http.StatusInternalServerError, "We saved your changes, but couldn't restart your service. A refresh will show its current status.", err)
			return
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(GithubServiceResponse{
		Id:             res.Id,
		ProjectId:      res.ProjectId,
		Name:           res.Name,
		Repo:           res.RepoName,
		RepoId:         res.RepoId,
		RootDir:        res.RootDir,
		Branch:         newBranch,
		Port:           res.Port,
		Status:         res.Status,
		PublicDomain:   res.PublicDomain,
		InternalDomain: res.PrivateDomain,
		Public:         res.Public,
		CreatedAt:      res.CreatedAt,
	})
}

func (app *Application) buildGithubServiceFromGit(svc store.GithubServicesTable, installationId int64, branch string, env map[string][]byte) {
	ctx, cancel := context.WithTimeout(context.Background(), buildTimeout)
	defer cancel()
	_ = app.deployGithubService(ctx, svc, githubBuild{InstallationId: installationId, Branch: branch, Env: env})
}

func (app *Application) RedeployGithubService(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}
	githubServiceId := mux.Vars(r)["github_service_id"]
	if githubServiceId == "" {
		writeError(w, http.StatusBadRequest, "A service ID is required.", nil)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}
	userId := claims.Subject

	svc, err := app.Store.GetGithubService(githubServiceId, userId)
	if err != nil {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}

	status := strings.ToLower(strings.TrimSpace(svc.Status))
	if status == "building" || status == "deploying" {
		writeError(w, http.StatusConflict, "That service is already deploying. Please wait for it to finish.", nil)
		return
	}

	connection, err := app.Store.GetGithubConnection(userId)
	if err != nil {
		writeError(w, http.StatusNotFound, "No GitHub connection found. Please install the GitHub App first.", err)
		return
	}

	branch := strings.TrimSpace(svc.Branch)
	if branch == "" {
		branch = "main"
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(GithubServiceResponse{
		Id:             svc.Id,
		ProjectId:      svc.ProjectId,
		Name:           svc.Name,
		Repo:           svc.RepoName,
		RepoId:         svc.RepoId,
		RootDir:        svc.RootDir,
		Branch:         branch,
		Port:           svc.Port,
		Status:         "building",
		PublicDomain:   svc.PublicDomain,
		InternalDomain: svc.PrivateDomain,
		Public:         svc.Public,
		CreatedAt:      svc.CreatedAt,
	})

	go app.buildGithubServiceFromGit(svc, connection.InstallationId, branch, nil)
}

func (app *Application) DeleteGithubService(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}
	githubServiceId := mux.Vars(r)["github_service_id"]
	if githubServiceId == "" {
		writeError(w, http.StatusBadRequest, "A service ID is required.", nil)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	svcBefore, err := app.Store.GetGithubService(githubServiceId, claims.Subject)
	if err != nil || svcBefore.ProjectId != projectId {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}

	if err := app.Store.DeleteGithubService(githubServiceId, claims.Subject); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't delete the service.", err)
		return
	}

	if err := app.Deploy.DeleteService(r.Context(), deploy.Service{
		Namespace: svcBefore.Namespace,
		Name:      svcBefore.ResourceName,
	}); err != nil {
		slog.Error("failed to clean up github service infrastructure", "service_id", githubServiceId, "err", err)
	}

	w.WriteHeader(204)
}

func (app *Application) DeleteGithubServices(w http.ResponseWriter, r *http.Request) {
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

	var req BulkDeleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "That deletion request wasn't valid.", err)
		return
	}

	if len(req.Ids) == 0 {
		writeError(w, http.StatusBadRequest, "At least one service ID is required.", nil)
		return
	}

	deleted := []string{}
	failed := []FailedDelete{}
	for _, id := range req.Ids {
		svcBefore, err := app.Store.GetGithubService(id, claims.Subject)
		if err != nil || svcBefore.ProjectId != projectId {
			failed = append(failed, FailedDelete{Id: id, Error: "We couldn't find that service."})
			continue
		}
		if err := app.Store.DeleteGithubService(id, claims.Subject); err != nil {
			failed = append(failed, FailedDelete{Id: id, Error: "Couldn't delete the service."})
			continue
		}
		if err := app.Deploy.DeleteService(r.Context(), deploy.Service{
			Namespace: svcBefore.Namespace,
			Name:      svcBefore.ResourceName,
		}); err != nil {
			slog.Error("failed to clean up github service infrastructure", "service_id", id, "err", err)
		}
		deleted = append(deleted, id)
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(BulkDeleteResponse{Deleted: deleted, Failed: failed}); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
		return
	}
}

func (app *Application) GetGithubServiceLogs(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}
	githubServiceId := mux.Vars(r)["github_service_id"]
	if githubServiceId == "" {
		writeError(w, http.StatusBadRequest, "A service ID is required.", nil)
		return
	}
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
	svc, err := app.Store.GetGithubService(githubServiceId, claims.Subject)
	if err != nil {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}
	app.streamServiceLogs(w, r, svc.Resource(), `repo=`+svc.RepoName+` branch=`+svc.Branch+` root_dir=`+svc.RootDir)
}

func ToGithubServicesResponse(tables []store.GithubServicesTable) []GithubServiceResponse {
	out := []GithubServiceResponse{}
	for _, t := range tables {
		branch := t.Branch
		if strings.TrimSpace(branch) == "" {
			branch = "main"
		}
		out = append(out, GithubServiceResponse{
			Id:             t.Id,
			ProjectId:      t.ProjectId,
			Name:           t.Name,
			Repo:           t.RepoName,
			RepoId:         t.RepoId,
			RootDir:        t.RootDir,
			Branch:         branch,
			Port:           t.Port,
			Status:         t.Status,
			PublicDomain:   t.PublicDomain,
			InternalDomain: t.PrivateDomain,
			Public:         t.Public,
			CreatedAt:      t.CreatedAt,
		})
	}
	return out
}

package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/kubernetes"
	"github.com/timmyjinks/tysoncloud/store"
	"github.com/timmyjinks/tysoncloud/util"
)

func (app *Application) GetService(w http.ResponseWriter, r *http.Request) {
	serviceId := mux.Vars(r)["service_id"]
	if serviceId == "" {
		writeError(w, http.StatusBadRequest, "A service ID is required.", nil)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	service, err := app.Store.GetService(serviceId, claims.Subject)
	if err != nil {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}

	env, err := app.Deploy.GetServiceEnv(r.Context(), deploy.Service{
		Namespace: service.Namespace,
		Name:      service.ResourceName,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the service's environment variables.", err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(ServiceResponse{
		Id:             service.Id,
		ProjectId:      service.ProjectId,
		EnvironmentId:  service.EnvironmentId,
		Name:           service.Name,
		Image:          service.Image,
		Port:           service.Port,
		Status:         service.Status,
		PublicDomain:   service.PublicDomain,
		InternalDomain: service.PrivateDomain,
		Public:         service.Public,
		Env:            env,
		CreatedAt:      service.CreatedAt,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
		return
	}
}

func (app *Application) GetServices(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}

	environment, ok := app.environmentOrProduction(w, projectId, r.URL.Query().Get("environment"))
	if !ok {
		return
	}
	services, err := app.Store.GetServices(environment.Id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the project's services.", err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(ToServicesResponse(services)); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
		return
	}
}

func (app *Application) GetAllServices(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	kind := r.URL.Query().Get("kind")
	switch kind {
	case "", "docker", "github", "database":
	default:
		writeError(w, http.StatusBadRequest, "A service's kind is docker, github or database.", nil)
		return
	}
	environment := r.URL.Query().Get("environment")

	var wg sync.WaitGroup
	var environments []store.UserEnvironmentsTable
	var services []store.ServicesTable
	var githubServices []store.GithubServicesTable
	var databases []store.DatabasesTable
	var environmentsErr, servicesErr, githubServicesErr, databasesErr error

	wg.Go(func() {
		environments, environmentsErr = app.Store.GetUserEnvironments(claims.Subject)
	})
	if kind == "" || kind == "docker" {
		wg.Go(func() {
			services, servicesErr = app.Store.GetUserServices(claims.Subject, environment)
		})
	}
	if kind == "" || kind == "github" {
		wg.Go(func() {
			githubServices, githubServicesErr = app.Store.GetUserGithubServices(claims.Subject, environment)
		})
	}
	if kind == "" || kind == "database" {
		wg.Go(func() {
			databases, databasesErr = app.Store.GetUserDatabases(claims.Subject, environment)
		})
	}
	wg.Wait()

	if err := errors.Join(environmentsErr, servicesErr, githubServicesErr, databasesErr); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load your services.", err)
		return
	}

	serviceResponses := ToServicesResponse(services)
	githubServiceResponses := ToGithubServicesResponse(githubServices)
	databaseResponses := app.databasesWithStatus(r.Context(), databases)

	items := []any{}
	for _, env := range environments {
		items = append(items, toServiceItems(env.ProjectName, env.EnvironmentsTable, serviceResponses, githubServiceResponses, databaseResponses)...)
	}
	writeJSON(w, http.StatusOK, items)
}

func (app *Application) GetServiceLogs(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}

	serviceId := mux.Vars(r)["service_id"]
	if serviceId == "" {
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

	service, err := app.Store.GetService(serviceId, claims.Subject)
	if err != nil {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}

	app.streamServiceLogs(w, r, service.Resource(), "")
}

func (app *Application) CreateService(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	var service ServiceCreateRequest
	if err := json.NewDecoder(r.Body).Decode(&service); err != nil {
		writeError(w, http.StatusBadRequest, "That service request wasn't valid.", err)
		return
	}

	if service.Name == "" {
		writeError(w, http.StatusBadRequest, "Service name is required.", nil)
		return
	}
	if service.Image == "" {
		writeError(w, http.StatusBadRequest, "A Docker image is required.", nil)
		return
	}
	if app.isInternalRegistryImage(service.Image) {
		writeError(w, http.StatusBadRequest, msgInternalRegistryImage, nil)
		return
	}
	if ok, err := util.ValidateEnv(service.Env); err != nil || !ok {
		writeError(w, http.StatusBadRequest, "Environment variables must be one KEY=value pair per line.", err)
		return
	}
	if service.Domain != nil {
		normalized := util.NormalizeDomain(*service.Domain)
		if normalized == "" {
			service.Domain = nil
		} else {
			if ok, _ := util.ValidateDomainLabel(normalized); !ok {
				writeError(w, http.StatusBadRequest, "Custom domain must be 1-63 characters, lowercase letters, numbers, and hyphens only, and cannot start or end with a hyphen.", nil)
				return
			}
			service.Domain = &normalized
		}
	}

	environment, ok := app.environmentForNew(w, projectId, service.EnvironmentId)
	if !ok {
		return
	}

	userId := claims.Subject

	domainRequested := service.Domain != nil

	res, err := app.Store.CreateService(userId, projectId, environment.Id, service.Name, service.Image, service.Domain, service.Port, isPublic(service.Public))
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

	if err := app.Deploy.CreateService(r.Context(), deploy.Service{
		Namespace: res.Namespace,
		Name:      res.ResourceName,
		Hostname:  res.PublicDomain,
		Env:       util.ParseEnv(service.Env),
		Image:     service.Image,
		Port:      service.Port,
	}, app.serviceVisibility(res.Id)); err != nil {
		if _, statusErr := app.Store.UpdateServiceStatus(res.Id, userId, "failed"); statusErr != nil {
			slog.Error("failed to mark service failed after deploy error", "service_id", res.Id, "err", statusErr)
		}
		writeError(w, http.StatusInternalServerError, "Your service was created, but we couldn't start it. A refresh will show its current status.", err)
		return
	}

	w.WriteHeader(http.StatusCreated)
}

func (app *Application) UpdateService(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}

	serviceId := mux.Vars(r)["service_id"]
	if serviceId == "" {
		writeError(w, http.StatusBadRequest, "A service ID is required.", nil)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	var service ServiceUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&service); err != nil {
		writeError(w, http.StatusBadRequest, "That service request wasn't valid.", err)
		return
	}

	var env string
	if service.Env != nil {
		if ok, err := util.ValidateEnv(*service.Env); err != nil || !ok {
			writeError(w, http.StatusBadRequest, "Environment variables must be one KEY=value pair per line.", err)
			return
		}
		env = *service.Env
	}

	if service.Name == nil || *service.Name == "" {
		writeError(w, http.StatusBadRequest, "Service name is required.", nil)
		return
	}
	if service.Image == nil || *service.Image == "" {
		writeError(w, http.StatusBadRequest, "A Docker image is required.", nil)
		return
	}
	if app.isInternalRegistryImage(*service.Image) {
		current, err := app.Store.GetServiceById(serviceId)
		if err != nil || current.Image != *service.Image {
			writeError(w, http.StatusBadRequest, msgInternalRegistryImage, err)
			return
		}
	}
	if service.Port == nil {
		writeError(w, http.StatusBadRequest, "A port is required.", nil)
		return
	}

	if service.Domain != nil {
		normalized := util.NormalizeDomain(*service.Domain)
		if normalized == "" {
			service.Domain = nil
		} else {
			if ok, _ := util.ValidateDomainLabel(normalized); !ok {
				writeError(w, http.StatusBadRequest, "Custom domain must be 1-63 characters, lowercase letters, numbers, and hyphens only, and cannot start or end with a hyphen.", nil)
				return
			}
			service.Domain = &normalized
		}
	}

	userId := claims.Subject

	domainRequested := service.Domain != nil

	before, err := app.Store.GetService(serviceId, userId)
	if err != nil {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}

	preview, ok := app.inPreview(w, before.Resource())
	if !ok {
		return
	}
	if preview {
		if *service.Name != before.Name || *service.Image != before.Image || changesPreview(before.Resource(), service.Domain, service.Public) {
			writeError(w, http.StatusBadRequest, msgPreviewEdit, nil)
			return
		}
		app.editPreviewResource(w, r, before.Resource(), service.Env, service.Port)
		return
	}

	res, err := app.Store.UpdateService(serviceId, userId, *service.Name, *service.Image, service.Domain, *service.Port, service.Public)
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

	if service.Public != nil {
		if err := app.switchVisibility(r.Context(), "service", deploy.Service{
			Namespace: res.Namespace,
			Name:      res.ResourceName,
			Hostname:  res.PublicDomain,
			Port:      res.Port,
		}, res.Id, res.EnvironmentId, before.Name, res.Public); err != nil {
			writeError(w, http.StatusInternalServerError, msgVisibilityNotApplied, err)
			return
		}
	}

	deployed := deploy.Service{
		Namespace: res.Namespace,
		Name:      res.ResourceName,
		Hostname:  res.PublicDomain,
		Env:       util.ParseEnv(env),
		Image:     *service.Image,
		Port:      *service.Port,
	}

	renamed := before.Name != res.Name || before.PublicDomain != res.PublicDomain || before.Public != res.Public
	if renamed && app.keepsRunning(r.Context(), before.Status, deployed) {
		if err := app.Deploy.SyncRoute(r.Context(), deployed, app.serviceVisibility(res.Id)); err != nil {
			writeError(w, http.StatusInternalServerError, msgDomainNotApplied, err)
		}
		return
	}

	if err := app.rollOutService(r.Context(), res.Id, userId, deployed); err != nil {
		writeError(w, http.StatusInternalServerError, "We saved your changes, but couldn't restart your service. A refresh will show its current status.", err)
		return
	}
}

// rollOutService replaces what a service runs. A service with a volume is
// replaced in the background, after its new image is pulled.
func (app *Application) rollOutService(ctx context.Context, id, userId string, deployed deploy.Service) error {
	// Written before the rollout starts, so it can't overwrite what
	// tysoncloud-status reports about the new pod.
	if _, err := app.Store.UpdateServiceStatus(id, userId, "pending"); err != nil {
		slog.Warn("failed to mark service pending", "service_id", id, "err", err)
	}

	pull, err := app.Deploy.StartPull(ctx, deployed)
	if err != nil {
		slog.Warn("couldn't pull the image ahead of the deploy, deploying without", "service_id", id, "err", err)
	}
	if pull != "" {
		go app.deployAfterPull(id, userId, deployed, pull)
		return nil
	}

	if err := app.Deploy.CreateService(ctx, deployed, app.serviceVisibility(id)); err != nil {
		if _, statusErr := app.Store.UpdateServiceStatus(id, userId, "failed"); statusErr != nil {
			slog.Error("failed to mark service failed after deploy error", "service_id", id, "err", statusErr)
		}
		return err
	}
	return nil
}

// deployAfterPull replaces a service with a volume once its new image is on the
// node. Until then, and if the pull never succeeds, the old version keeps
// running.
func (app *Application) deployAfterPull(id, userId string, service deploy.Service, pull string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	setStatus := func(status string) {
		if _, err := app.Store.UpdateServiceStatus(id, userId, status); err != nil {
			slog.Error("failed to update service status", "service_id", id, "status", status, "err", err)
		}
	}

	pulled, err := app.Deploy.WaitForPull(ctx, service, pull, func() { setStatus("failed") })
	if errors.Is(err, kubernetes.ErrPullSuperseded) {
		return
	}
	if err == nil {
		setStatus("pending")
		service.ImagePulled = pulled
		err = app.Deploy.CreateService(ctx, service, app.serviceVisibility(id))
	}
	if err != nil {
		slog.Error("deploy failed", "service_id", id, "err", err)
		setStatus("failed")
	}
}

func (app *Application) DeleteService(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}

	serviceId := mux.Vars(r)["service_id"]
	if serviceId == "" {
		writeError(w, http.StatusBadRequest, "A service ID is required.", nil)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	service, err := app.Store.GetService(serviceId, claims.Subject)
	if err != nil || service.ProjectId != projectId {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}

	if err := app.Store.DeleteService(serviceId, claims.Subject); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't delete the service.", err)
		return
	}

	if err := app.Deploy.DeleteService(r.Context(), deploy.Service{
		Namespace: service.Namespace,
		Name:      service.ResourceName,
	}); err != nil {
		slog.Error("failed to clean up service infrastructure", "service_id", serviceId, "err", err)
	}

	w.WriteHeader(204)
}

func (app *Application) DeleteServices(w http.ResponseWriter, r *http.Request) {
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
	for _, serviceId := range req.Ids {
		service, err := app.Store.GetService(serviceId, claims.Subject)
		if err != nil || service.ProjectId != projectId {
			failed = append(failed, FailedDelete{Id: serviceId, Error: "We couldn't find that service."})
			continue
		}

		if err := app.Store.DeleteService(serviceId, claims.Subject); err != nil {
			failed = append(failed, FailedDelete{Id: serviceId, Error: "Couldn't delete the service."})
			continue
		}

		if err := app.Deploy.DeleteService(r.Context(), deploy.Service{
			Namespace: service.Namespace,
			Name:      service.ResourceName,
		}); err != nil {
			slog.Error("failed to clean up service infrastructure", "service_id", serviceId, "err", err)
		}

		deleted = append(deleted, serviceId)
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(BulkDeleteResponse{Deleted: deleted, Failed: failed}); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
		return
	}
}

func ToServicesResponse(servicesTable []store.ServicesTable) []ServiceResponse {
	var services []ServiceResponse = []ServiceResponse{}
	for _, service := range servicesTable {
		services = append(services, ServiceResponse{
			Id:             service.Id,
			ProjectId:      service.ProjectId,
			EnvironmentId:  service.EnvironmentId,
			Name:           service.Name,
			Image:          service.Image,
			Port:           service.Port,
			Status:         service.Status,
			PublicDomain:   service.PublicDomain,
			InternalDomain: service.PrivateDomain,
			Public:         service.Public,
			CreatedAt:      service.CreatedAt,
		})
	}
	return services
}

package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/kubernetes"
	"github.com/timmyjinks/tysoncloud/store"
)

const (
	databaseStatusTimeout = time.Second
	maxStatusReads        = 16
)

func (app *Application) GetDatabase(w http.ResponseWriter, r *http.Request) {
	databaseId := mux.Vars(r)["database_id"]
	if databaseId == "" {
		writeError(w, http.StatusBadRequest, "A database ID is required.", nil)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	database, err := app.Store.GetDatabase(databaseId, claims.Subject)
	if err != nil {
		writeError(w, http.StatusNotFound, "We couldn't find that database.", err)
		return
	}

	status := app.Deploy.DatabaseStatus(r.Context(), deploy.Database{
		Namespace: database.Namespace,
		Name:      database.ResourceName,
	})

	env, err := app.Deploy.GetServiceEnv(r.Context(), deploy.Service{
		Namespace: database.Namespace,
		Name:      database.ResourceName + "-app",
	})
	if err != nil {
		// The rest of the database is still worth showing.
		slog.Error("couldn't load database connection details", "database_id", database.Id, "err", err)
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(DatabaseResponse{
		Id:             database.Id,
		ProjectId:      database.ProjectId,
		EnvironmentId:  database.EnvironmentId,
		Name:           database.Name,
		Engine:         database.Engine,
		Port:           database.Port,
		Storage:        database.StorageGB,
		InternalDomain: database.InternalDomain,
		Env:            env,
		Status:         status.Status,
		StatusReason:   status.Reason,
		CreatedAt:      database.CreatedAt,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
		return
	}
}

func (app *Application) GetDatabases(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}

	environment, ok := app.environmentOrProduction(w, projectId, r.URL.Query().Get("environment"))
	if !ok {
		return
	}
	databases, err := app.Store.GetDatabases(environment.Id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't load the project's databases.", err)
		return
	}

	response := ToDatabasesResponse(databases)
	if len(databases) > 0 {
		names := make([]string, len(databases))
		for i, database := range databases {
			names[i] = database.ResourceName
		}
		statuses := app.Deploy.DatabaseStatuses(r.Context(), environment.Namespace, names)
		for i, name := range names {
			response[i].Status, response[i].StatusReason = statuses[name].Status, statuses[name].Reason
		}
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
		return
	}
}

func (app *Application) CreateDatabase(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	var database DatabaseCreateRequest
	if err := json.NewDecoder(r.Body).Decode(&database); err != nil {
		writeError(w, http.StatusBadRequest, "That database request wasn't valid.", err)
		return
	}

	if database.Name == "" {
		writeError(w, http.StatusBadRequest, "Database name is required.", nil)
		return
	}

	port, err := getPort(database.Engine)
	if err != nil {
		writeError(w, http.StatusBadRequest, "That database engine isn't supported.", err)
		return
	}

	environment, ok := app.environmentForNew(w, projectId, database.EnvironmentId)
	if !ok {
		return
	}

	userId := claims.Subject

	res, err := app.Store.CreateDatabase(userId, projectId, environment.Id, database.Name, database.Engine, port, database.StorageGB)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't create the database.", err)
		return
	}

	if err := app.Deploy.CreateDatabase(r.Context(), deploy.Database{
		Namespace: res.Namespace,
		Name:      res.ResourceName,
		Engine:    database.Engine,
		StorageGB: database.StorageGB,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "Your database was created, but we couldn't finish setting it up. A refresh will show its current status.", err)
		return
	}

	w.WriteHeader(http.StatusCreated)
}

func (app *Application) UpdateDatabase(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}

	databaseId := mux.Vars(r)["database_id"]
	if databaseId == "" {
		writeError(w, http.StatusBadRequest, "A database ID is required.", nil)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	var database DatabaseUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&database); err != nil {
		writeError(w, http.StatusBadRequest, "That database request wasn't valid.", err)
		return
	}

	if database.Name == nil || *database.Name == "" {
		writeError(w, http.StatusBadRequest, "Database name is required.", nil)
		return
	}
	if database.Engine == nil || *database.Engine == "" {
		writeError(w, http.StatusBadRequest, "A database engine is required.", nil)
		return
	}
	if database.StorageGB == nil {
		writeError(w, http.StatusBadRequest, "A storage amount is required.", nil)
		return
	}

	userId := claims.Subject

	before, err := app.Store.GetDatabase(databaseId, userId)
	if err != nil {
		writeError(w, http.StatusNotFound, "We couldn't find that database.", err)
		return
	}
	preview, ok := app.inPreview(w, before.Resource())
	if !ok {
		return
	}
	if preview {
		writeError(w, http.StatusBadRequest, "Databases can't be edited in preview environments.", nil)
		return
	}

	res, err := app.Store.UpdateDatabase(databaseId, userId, *database.Name, *database.StorageGB)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't save the database.", err)
		return
	}

	if err := app.Deploy.CreateDatabase(r.Context(), deploy.Database{
		Namespace: res.Namespace,
		Name:      res.ResourceName,
		Engine:    res.Engine,
		StorageGB: *database.StorageGB,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "We saved your changes, but couldn't apply them to your database. A refresh will show its current status.", err)
		return
	}
}

func (app *Application) DeleteDatabase(w http.ResponseWriter, r *http.Request) {
	projectId := mux.Vars(r)["project_id"]
	if projectId == "" {
		writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
		return
	}

	databaseId := mux.Vars(r)["database_id"]
	if databaseId == "" {
		writeError(w, http.StatusBadRequest, "A database ID is required.", nil)
		return
	}

	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	database, err := app.Store.GetDatabase(databaseId, claims.Subject)
	if err != nil || database.ProjectId != projectId {
		writeError(w, http.StatusNotFound, "We couldn't find that database.", err)
		return
	}

	if err := app.Store.DeleteDatabase(databaseId, claims.Subject); err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't delete the database.", err)
		return
	}

	if err := app.Deploy.DeleteDatabase(r.Context(), deploy.Database{
		Namespace: database.Namespace,
		Name:      database.ResourceName,
		Engine:    "postgres",
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "Your database was deleted, but we couldn't fully clean it up.", err)
		return
	}

	w.WriteHeader(204)
}

func (app *Application) DeleteDatabases(w http.ResponseWriter, r *http.Request) {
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
		writeError(w, http.StatusBadRequest, "At least one database ID is required.", nil)
		return
	}

	deleted := []string{}
	failed := []FailedDelete{}
	for _, databaseId := range req.Ids {
		database, err := app.Store.GetDatabase(databaseId, claims.Subject)
		if err != nil || database.ProjectId != projectId {
			failed = append(failed, FailedDelete{Id: databaseId, Error: "We couldn't find that database."})
			continue
		}

		if err := app.Store.DeleteDatabase(databaseId, claims.Subject); err != nil {
			failed = append(failed, FailedDelete{Id: databaseId, Error: "Couldn't delete the database."})
			continue
		}

		if err := app.Deploy.DeleteDatabase(r.Context(), deploy.Database{
			Namespace: database.Namespace,
			Name:      database.ResourceName,
			Engine:    "postgres",
		}); err != nil {
			slog.Error("failed to clean up database infrastructure", "database_id", databaseId, "err", err)
		}

		deleted = append(deleted, databaseId)
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(BulkDeleteResponse{Deleted: deleted, Failed: failed}); err != nil {
		writeError(w, http.StatusInternalServerError, msgServerError, err)
		return
	}
}

func (app *Application) databasesWithStatus(ctx context.Context, databases []store.DatabasesTable) []DatabaseResponse {
	ctx, cancel := context.WithTimeout(ctx, databaseStatusTimeout)
	defer cancel()

	namesByNamespace := map[string][]string{}
	for _, database := range databases {
		namesByNamespace[database.Namespace] = append(namesByNamespace[database.Namespace], database.ResourceName)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	statuses := map[string]kubernetes.DatabaseStatus{}
	slots := make(chan struct{}, maxStatusReads)
	for namespace, names := range namesByNamespace {
		wg.Go(func() {
			slots <- struct{}{}
			found := app.Deploy.DatabaseStatuses(ctx, namespace, names)
			<-slots

			mu.Lock()
			for name, status := range found {
				statuses[name] = status
			}
			mu.Unlock()
		})
	}
	wg.Wait()

	response := ToDatabasesResponse(databases)
	for i, database := range databases {
		response[i].Status = statuses[database.ResourceName].Status
		response[i].StatusReason = statuses[database.ResourceName].Reason
	}
	return response
}

func ToDatabasesResponse(databasesTable []store.DatabasesTable) []DatabaseResponse {
	var databases []DatabaseResponse = []DatabaseResponse{}
	for _, database := range databasesTable {
		databases = append(databases, DatabaseResponse{
			Id:             database.Id,
			ProjectId:      database.ProjectId,
			EnvironmentId:  database.EnvironmentId,
			Name:           database.Name,
			Engine:         database.Engine,
			Port:           database.Port,
			Storage:        database.StorageGB,
			InternalDomain: database.InternalDomain,
			CreatedAt:      database.CreatedAt,
		})
	}
	return databases
}

func getPort(engine string) (int32, error) {
	switch engine {
	case "postgres":
		return 5432, nil
	default:
		return -1, invalidPort
	}
}

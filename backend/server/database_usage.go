package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
	"github.com/timmyjinks/tysoncloud/deploy"
)

const usageTimeout = 3 * time.Second

// DatabaseUsageResponse has no sizes when Available is false.
type DatabaseUsageResponse struct {
	Available bool   `json:"available"`
	DataBytes *int64 `json:"data_bytes,omitempty"`
	WALBytes  *int64 `json:"wal_bytes,omitempty"`
}

// GetDatabaseUsage is separate from GetDatabase so that a database which is
// slow to answer doesn't delay its connection details.
func (app *Application) GetDatabaseUsage(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	database, err := app.Store.GetDatabase(mux.Vars(r)["database_id"], claims.Subject)
	if err != nil {
		writeError(w, http.StatusNotFound, "We couldn't find that database.", err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), usageTimeout)
	defer cancel()

	var response DatabaseUsageResponse
	usage, err := app.Deploy.DatabaseUsage(ctx, deploy.Database{
		Namespace: "proj-" + database.ProjectId,
		Name:      database.ResourceName,
	})
	if err != nil {
		slog.Warn("database usage unavailable", "database_id", database.Id, "err", err)
	} else {
		response = DatabaseUsageResponse{Available: true, DataBytes: &usage.DataBytes, WALBytes: usage.WALBytes}
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		slog.Error("write database usage", "err", err)
	}
}

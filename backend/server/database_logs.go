package server

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
	"github.com/timmyjinks/tysoncloud/deploy"
)

// GetDatabaseLogs streams a database's logs over a websocket, in the same
// messages as the service log streams.
func (app *Application) GetDatabaseLogs(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}

	database, err := app.Store.GetDatabase(mux.Vars(r)["database_id"], claims.Subject)
	if err != nil || database.ProjectId != mux.Vars(r)["project_id"] {
		writeError(w, http.StatusNotFound, "We couldn't find that database.", err)
		return
	}

	upgrader := app.newUpgrader()
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("log stream upgrade failed", "err", err)
		return
	}
	defer ws.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// A database that isn't starting has nothing new to write, so only reading
	// notices that the client has gone.
	ws.SetReadLimit(512)
	go func() {
		defer cancel()
		for {
			if _, _, err := ws.NextReader(); err != nil {
				return
			}
		}
	}()

	lines := make(chan string)
	go func() {
		defer close(lines)
		err := app.Deploy.GetDatabaseLogs(ctx, deploy.Database{
			Namespace: "proj-" + database.ProjectId,
			Name:      database.ResourceName,
		}, lines)
		if err != nil && ctx.Err() == nil {
			slog.Error("log stream failed", "database_id", database.Id, "err", err)
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case line, ok := <-lines:
			if !ok {
				return
			}
			_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := ws.WriteJSON(struct {
				Message string `json:"message"`
			}{Message: line}); err != nil {
				return
			}
		}
	}
}

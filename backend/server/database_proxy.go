package server

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
)

const (
	databaseDialTimeout   = 10 * time.Second
	maxDatabaseProxyTime  = 12 * time.Hour
	maxDatabaseProxyConns = 50
)

// ProxyDatabase tunnels one TCP connection to a database over a websocket. The
// address always comes from the store, never from the request.
func (app *Application) ProxyDatabase(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}
	user := claims.Subject

	database, err := app.Store.GetDatabase(mux.Vars(r)["database_id"], user)
	if err != nil || database.ProjectId != mux.Vars(r)["project_id"] {
		writeError(w, http.StatusNotFound, "We couldn't find that database.", err)
		return
	}

	if !app.databaseProxies.acquire(user, maxDatabaseProxyConns) {
		writeError(w, http.StatusTooManyRequests, "You have too many open database connections. Close some and try again.", nil)
		return
	}
	defer app.databaseProxies.release(user)

	conn, err := app.dialDatabase(r.Context(), net.JoinHostPort(database.InternalDomain, strconv.Itoa(int(database.Port))))
	if err != nil {
		writeError(w, http.StatusBadGateway, "Couldn't connect to the database. It may still be starting.", err)
		return
	}
	defer conn.Close()

	upgrader := app.newUpgrader()
	upgrader.ReadBufferSize = tunnelBufferSize
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("database proxy upgrade failed", "err", err)
		return
	}
	defer ws.Close()

	expiry := time.AfterFunc(maxDatabaseProxyTime, func() {
		ws.Close()
		conn.Close()
	})
	defer expiry.Stop()

	start := time.Now()
	slog.Info("database proxy opened", "user_id", user, "database_id", database.Id)
	received, sent := tunnel(ws, conn)
	slog.Info("database proxy closed", "user_id", user, "database_id", database.Id,
		"duration", time.Since(start).Round(time.Millisecond), "received_bytes", received, "sent_bytes", sent)
}

func (app *Application) dialDatabase(ctx context.Context, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, databaseDialTimeout)
	defer cancel()
	if app.dial != nil {
		return app.dial(ctx, "tcp", addr)
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
}

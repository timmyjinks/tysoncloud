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
	proxyDialTimeout = 10 * time.Second
	maxProxyTime     = 12 * time.Hour
	maxProxyConns    = 50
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

	app.proxyTCP(w, r, user, "database", database.Id, database.InternalDomain, database.Port)
}

// ProxyService is ProxyDatabase for a service deployed from an image.
func (app *Application) ProxyService(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}
	service, err := app.Store.GetService(mux.Vars(r)["service_id"], claims.Subject)
	if err != nil || service.ProjectId != mux.Vars(r)["project_id"] {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}
	app.proxyTCP(w, r, claims.Subject, "service", service.Id, service.PrivateDomain, service.Port)
}

// ProxyGithubService is ProxyDatabase for a service built from GitHub.
func (app *Application) ProxyGithubService(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}
	service, err := app.Store.GetGithubService(mux.Vars(r)["github_service_id"], claims.Subject)
	if err != nil || service.ProjectId != mux.Vars(r)["project_id"] {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}
	app.proxyTCP(w, r, claims.Subject, "service", service.Id, service.PrivateDomain, service.Port)
}

// proxyTCP tunnels to host, which must come from the store. kind names the
// target in messages.
func (app *Application) proxyTCP(w http.ResponseWriter, r *http.Request, user, kind, id, host string, port int32) {
	if !app.proxies.acquire(user, maxProxyConns) {
		writeError(w, http.StatusTooManyRequests, "You have too many proxied connections open. Close some and try again.", nil)
		return
	}
	defer app.proxies.release(user)

	conn, err := app.dialTarget(r.Context(), net.JoinHostPort(host, strconv.Itoa(int(port))))
	if err != nil {
		writeError(w, http.StatusBadGateway, "Couldn't connect to the "+kind+". It may still be starting.", err)
		return
	}
	defer conn.Close()

	upgrader := app.newUpgrader()
	upgrader.ReadBufferSize = tunnelBufferSize
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("proxy upgrade failed", "err", err)
		return
	}
	defer ws.Close()

	expiry := time.AfterFunc(maxProxyTime, func() {
		ws.Close()
		conn.Close()
	})
	defer expiry.Stop()

	start := time.Now()
	slog.Info("proxy opened", "user_id", user, "kind", kind, "id", id)
	received, sent := tunnel(ws, conn)
	slog.Info("proxy closed", "user_id", user, "kind", kind, "id", id,
		"duration", time.Since(start).Round(time.Millisecond), "received_bytes", received, "sent_bytes", sent)
}

func (app *Application) dialTarget(ctx context.Context, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, proxyDialTimeout)
	defer cancel()
	if app.dial != nil {
		return app.dial(ctx, "tcp", addr)
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
}

package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/store"
)

// streamServiceLogs streams a service's logs over a websocket. A GitHub service
// that is being built streams its build instead. source describes where it is
// built from, for the first line of those logs.
func (app *Application) streamServiceLogs(w http.ResponseWriter, r *http.Request, res store.EnvironmentResource, source string) {
	previous := previousRequested(r)
	upgrader := app.newUpgrader()
	ws, err := upgrader.Upgrade(w, r, http.Header{})
	if err != nil {
		slog.Error("log stream upgrade failed", "err", err)
		return
	}
	defer ws.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	target := deploy.Service{Namespace: res.Namespace, Name: res.ResourceName}
	status := strings.ToLower(strings.TrimSpace(res.Status))
	lines := make(chan string, 64)
	if !previous && res.Type == "github_service" && app.showsBuildLogs(ctx, status, target) {
		subscription, build, earlier := app.Github.SubscribeBuildLogs(res.Id)
		defer app.Github.UnsubscribeBuildLogs(res.Id, subscription)
		state := fmt.Sprintf("[state] %s %s domain=%s public=%t port=%d", res.Status, source, res.PublicDomain, res.Public, res.Port)
		go sendBuildLogs(ctx, lines, append([]string{state}, earlier...), build)
	} else {
		go func() {
			defer close(lines)
			var err error
			switch {
			case previous:
				err = app.Deploy.GetServicePreviousLogs(ctx, target, lines)
			case status == "pending" || status == "failed":
				err = app.Deploy.GetServiceDiagnosticLogs(ctx, target, lines)
			default:
				err = app.Deploy.GetServiceLogs(ctx, target, lines)
			}
			if err != nil && ctx.Err() == nil {
				slog.Error("log stream failed", "type", res.Type, "id", res.Id, "status", res.Status, "err", err)
			}
		}()
	}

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

func sendBuildLogs(ctx context.Context, lines chan<- string, earlier []string, build <-chan string) {
	defer close(lines)
	send := func(line string) bool {
		select {
		case lines <- line:
			return true
		case <-ctx.Done():
			return false
		}
	}
	for _, line := range earlier {
		if !send(line) {
			return
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case line, ok := <-build:
			if !ok || !send(line) {
				return
			}
		}
	}
}

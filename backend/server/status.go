package server

import (
	"context"
	"time"

	"github.com/timmyjinks/tysoncloud/deploy"
)

var (
	statusPollInterval = 3 * time.Second
	statusFollowLimit  = 5 * time.Minute
)

// followStatus calls onChange whenever a rollout's status changes, until the
// service is running. It gives up after statusFollowLimit, because a service
// that never listens on its port stays pending.
func followStatus(ctx context.Context, get func() (string, error), onChange func()) {
	ctx, cancel := context.WithTimeout(ctx, statusFollowLimit)
	defer cancel()
	ticker := time.NewTicker(statusPollInterval)
	defer ticker.Stop()

	last := "pending"
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		status, err := get()
		if err != nil {
			return
		}
		if status != last {
			last = status
			onChange()
		}
		if status == "running" {
			return
		}
	}
}

// keepsRunning reports whether an edit leaves the container as it is, so the
// service doesn't need a restart. Services that aren't running are redeployed.
func (app *Application) keepsRunning(ctx context.Context, status string, service deploy.Service) bool {
	if status != "running" {
		return false
	}
	unchanged, err := app.Deploy.RunsUnchanged(ctx, service)
	return err == nil && unchanged
}

// showsBuildLogs reports whether a GitHub service's log stream should show its
// build. A pending service whose container has started shows the container's
// logs instead, so one that never becomes ready can be debugged.
func (app *Application) showsBuildLogs(ctx context.Context, status string, service deploy.Service) bool {
	switch status {
	case "building", "deploying", "":
		return true
	case "pending":
		_, err := app.Deploy.RunningPod(ctx, service)
		return err != nil
	}
	return false
}

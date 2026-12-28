package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/store"
	"github.com/timmyjinks/tysoncloud/util"
)

const msgVisibilityNotApplied = "We saved your changes, but couldn't finish turning the public domain on or off. Please try again."

const msgDomainNotApplied = "We saved your changes, but couldn't update the public domain. Please try again."

// GetFeatures lets a client check for an option before using it, since the API
// ignores request fields it doesn't know.
func (app *Application) GetFeatures(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(FeaturesResponse{PrivateServices: true, PreviousLogs: true})
}

func isPublic(requested *bool) bool {
	return requested == nil || *requested
}

func (app *Application) serviceVisibility(id string) deploy.Visibility {
	return func() (bool, error) { return app.Store.IsServicePublic(id) }
}

func (app *Application) githubServiceVisibility(id string) deploy.Visibility {
	return func() (bool, error) { return app.Store.IsGithubServicePublic(id) }
}

func (app *Application) visibility(sourceType, id string) deploy.Visibility {
	if sourceType == "service" {
		return app.serviceVisibility(id)
	}
	return app.githubServiceVisibility(id)
}

func shownPreviewHostname(src store.PreviewEnvironmentSource, prNumber int) string {
	if src.Type != "database" && !src.Public {
		return ""
	}
	return util.PreviewHostname(src.Id, prNumber)
}

// switchVisibility changes the route before anything is rebuilt or restarted, so
// a failed build can't leave a private service reachable.
func (app *Application) switchVisibility(ctx context.Context, sourceType string, service deploy.Service, id, projectId, name string, public bool) error {
	ctx = context.WithoutCancel(ctx)
	if err := app.Deploy.SyncRoute(ctx, service, app.visibility(sourceType, id)); err != nil || public {
		return err
	}
	return app.hidePreviewCopies(ctx, sourceType, projectId, name)
}

// hidePreviewCopies makes the open preview copies of a service that was just
// made private follow it. Copies of a service that becomes public again wait
// for the pull request's next deploy.
func (app *Application) hidePreviewCopies(ctx context.Context, sourceType, projectId, name string) error {
	envs, _, err := app.Store.GetPreviewEnvironmentsForProject(projectId)
	if err != nil {
		return err
	}
	var errs []error
	for _, env := range envs {
		copies, err := app.Store.HidePreviewCopies(sourceType, projectId, store.PreviewCopyName(name, env.Pr))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, copy := range copies {
			errs = append(errs, app.Deploy.SyncRoute(ctx, deploy.Service{
				Namespace: env.Namespace,
				Name:      util.PreviewResourceName(copy.ResourceName, env.Pr),
				Hostname:  util.PreviewHostname(copy.Id, env.Pr),
				Port:      copy.Port,
			}, app.visibility(sourceType, copy.Id)))
		}
	}
	return errors.Join(errs...)
}

package server

import (
	"context"
	"errors"
	"log/slog"

	"github.com/timmyjinks/tysoncloud/github"
)

func (app *Application) savePreviewCommentID(repoId int64, prNumber int, id int64) {
	if err := app.Store.SetPreviewCommentID(repoId, prNumber, id); err != nil {
		slog.Warn("preview: failed to save comment id", "repo_id", repoId, "pr", prNumber, "err", err)
	}
}

func (app *Application) updatePreviewComment(ctx context.Context, token, repo string, repoId int64, prNumber int, marker, body string) (bool, error) {
	stored, err := app.Store.GetPreviewCommentID(repoId, prNumber)
	if err != nil {
		slog.Warn("preview: failed to read comment id", "repo_id", repoId, "pr", prNumber, "err", err)
	}
	if stored != 0 {
		err := app.Github.UpdatePRComment(ctx, token, repo, stored, body)
		if !errors.Is(err, github.ErrCommentNotFound) {
			return err == nil, err
		}
	}
	id, err := app.Github.FindPRCommentByMarker(ctx, token, repo, prNumber, marker)
	if err != nil || id == 0 {
		return false, err
	}
	if err := app.Github.UpdatePRComment(ctx, token, repo, id, body); err != nil {
		return false, err
	}
	app.savePreviewCommentID(repoId, prNumber, id)
	return true, nil
}

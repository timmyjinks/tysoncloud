package server

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/timmyjinks/tysoncloud/github"
)

type previewComment struct {
	sync.Mutex
	key     string
	id      int64
	headSHA string
	headAt  time.Time
}

var (
	previewCommentMu sync.Mutex
	previewComments  = map[string]*previewComment{}
)

func previewCommentFor(repoId int64, prNumber int) *previewComment {
	key := strconv.FormatInt(repoId, 10) + ":" + strconv.Itoa(prNumber)
	comment, ok := previewComments[key]
	if !ok {
		comment = &previewComment{key: key}
		previewComments[key] = comment
	}
	return comment
}

func lockPreviewComment(repoId int64, prNumber int) *previewComment {
	for {
		previewCommentMu.Lock()
		comment := previewCommentFor(repoId, prNumber)
		previewCommentMu.Unlock()

		comment.Lock()
		previewCommentMu.Lock()
		current := previewComments[comment.key] == comment
		previewCommentMu.Unlock()
		if current {
			return comment
		}
		comment.Unlock()
	}
}

func (c *previewComment) forget() {
	previewCommentMu.Lock()
	defer previewCommentMu.Unlock()
	delete(previewComments, c.key)
}

func forgetPreviewComment(repoId int64, prNumber int) {
	comment := lockPreviewComment(repoId, prNumber)
	defer comment.Unlock()
	comment.forget()
}

func notePreviewHead(pr pullRequest) {
	previewCommentMu.Lock()
	defer previewCommentMu.Unlock()
	comment := previewCommentFor(pr.RepoId, pr.Number)
	if !pr.HeadAt.Before(comment.headAt) {
		comment.headSHA, comment.headAt = pr.HeadSHA, pr.HeadAt
	}
}

func (c *previewComment) newestHead(pr pullRequest) string {
	previewCommentMu.Lock()
	defer previewCommentMu.Unlock()
	if c.headSHA == "" || pr.HeadAt.After(c.headAt) {
		c.headSHA, c.headAt = pr.HeadSHA, pr.HeadAt
	}
	return c.headSHA
}

func (app *Application) updatePreviewComment(ctx context.Context, token, repo string, prNumber int, comment *previewComment, marker, body string) (bool, error) {
	if comment.id != 0 {
		err := app.Github.UpdatePRComment(ctx, token, repo, comment.id, body)
		if !errors.Is(err, github.ErrCommentNotFound) {
			return err == nil, err
		}
		comment.id = 0
	}
	id, err := app.Github.FindPRCommentByMarker(ctx, token, repo, prNumber, marker)
	if err != nil || id == 0 {
		return false, err
	}
	if err := app.Github.UpdatePRComment(ctx, token, repo, id, body); err != nil {
		return false, err
	}
	comment.id = id
	return true, nil
}

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/timmyjinks/tysoncloud/buildclaim"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/timmyjinks/tysoncloud/store"
	"github.com/timmyjinks/tysoncloud/util"
)

func (app *Application) GithubWebhook(w http.ResponseWriter, r *http.Request) {
	eventType := r.Header.Get("X-GitHub-Event")
	if eventType == "" {
		eventType = r.Header.Get("X-Github-Event")
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		http.Error(w, "could not read body", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	if !app.Github.VerifyWebhookSignature(r.Header.Get("X-Hub-Signature-256"), body) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	arrival := app.claims.Arrive()

	switch eventType {
	case "ping":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"msg":"pong"}`))
		return

	case "push":
		var payload struct {
			Ref          string `json:"ref"`
			Deleted      bool   `json:"deleted"`
			HeadCommitID string `json:"after"`
			Repository   struct {
				Id       int64  `json:"id"`
				FullName string `json:"full_name"`
			} `json:"repository"`
			Installation struct {
				Id int64 `json:"id"`
			} `json:"installation"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return
		}
		if payload.Deleted {
			w.WriteHeader(http.StatusOK)
			return
		}
		pushedBranch := strings.TrimPrefix(payload.Ref, "refs/heads/")
		if pushedBranch == "" || strings.HasPrefix(payload.Ref, "refs/tags/") {
			slog.Info("webhook push: ignoring non-branch ref", "ref", payload.Ref, "repo_id", payload.Repository.Id, "repo", payload.Repository.FullName)
			w.WriteHeader(http.StatusOK)
			return
		}
		if payload.Repository.Id == 0 {
			http.Error(w, "missing repository.id", http.StatusBadRequest)
			return
		}

		if payload.Installation.Id == 0 {
			slog.Warn("webhook push: missing installation.id", "repo_id", payload.Repository.Id)
			http.Error(w, "missing installation.id", http.StatusForbidden)
			return
		}

		repoId := payload.Repository.Id
		installationId := strconv.FormatInt(payload.Installation.Id, 10)

		services, err := app.Store.GetPushServicesByRepoId(repoId)
		if err != nil {
			slog.Error("failed to lookup github services by repo_id", "repo_id", repoId, "err", err)
			http.Error(w, "lookup failed", http.StatusInternalServerError)
			return
		}
		if len(services) == 0 {
			slog.Info("webhook push: no services for repo", "repo_id", repoId, "repo", payload.Repository.FullName)
			w.WriteHeader(http.StatusOK)
			return
		}

		conn, err := app.Store.GetGithubConnectionByInstallationId(installationId)
		if err != nil {
			slog.Warn("webhook push: unknown installation", "installation_id", installationId, "repo_id", repoId, "err", err)
			http.Error(w, "unknown installation", http.StatusForbidden)
			return
		}
		authorized := false
		for _, svc := range services {
			if svc.GithubConnectionId == conn.Id {
				authorized = true
				break
			}
		}
		if !authorized {
			slog.Warn("webhook push: installation not authorized for repo services", "installation_id", installationId, "repo_id", repoId)
			http.Error(w, "installation not authorized for this repo", http.StatusForbidden)
			return
		}

		accessToken, err := app.Github.GetInstallationToken(r.Context(), installationId)
		if err != nil || accessToken == "" {
			slog.Error("webhook push: failed to mint installation token", "installation_id", installationId, "repo_id", repoId, "err", err)
			http.Error(w, "could not authenticate to github", http.StatusInternalServerError)
			return
		}

		tag := payload.HeadCommitID
		if len(tag) > 12 {
			tag = tag[:12]
		}
		type pushBuild struct {
			service store.GithubServicesTable
			claim   *buildclaim.Claim
		}
		var builds []pushBuild
		for _, svc := range services {
			svcBranch := strings.TrimSpace(svc.Branch)
			if svcBranch == "" {
				svcBranch = "main"
			}
			if svcBranch != pushedBranch {
				slog.Info("webhook push: ignoring branch mismatch", "service_id", svc.Id, "service_branch", svcBranch, "pushed_branch", pushedBranch, "repo_id", repoId)
				continue
			}
			if svc.GithubConnectionId != conn.Id {
				slog.Warn("skipping service not belonging to installation", "service_id", svc.Id, "installation_id", installationId)
				continue
			}
			builds = append(builds, pushBuild{svc, app.claims.Claim("push:"+svc.Id, arrival)})
		}

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			for _, build := range builds {
				_ = app.deployGithubService(ctx, build.service, githubBuild{
					InstallationId: conn.InstallationId,
					Token:          accessToken,
					Branch:         pushedBranch,
					Tag:            tag,
					Claim:          build.claim,
				})
			}
		}()

		w.WriteHeader(http.StatusAccepted)
		return

	case "installation", "installation_repositories":
		var payload struct {
			Action       string `json:"action"`
			Installation struct {
				Id int64 `json:"id"`
			} `json:"installation"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return
		}
		installationId := strconv.FormatInt(payload.Installation.Id, 10)
		if installationId == "0" {
			http.Error(w, "missing installation.id", http.StatusBadRequest)
			return
		}
		app.Github.ForgetInstallationToken(installationId)
		switch payload.Action {
		case "created":
			slog.Info("github installation created", "installation_id", installationId)
		case "deleted":
			if err := app.Store.DeleteGithubConnectionByInstallationId(installationId); err != nil {
				slog.Error("failed to delete github connection on uninstall", "installation_id", installationId, "err", err)
				http.Error(w, "delete failed", http.StatusInternalServerError)
				return
			}
			slog.Info("github installation deleted", "installation_id", installationId)
		default:
			slog.Info("unhandled installation action", "action", payload.Action)
		}
		w.WriteHeader(http.StatusOK)
		return
	case "pull_request":
		var payload struct {
			Action      string `json:"action"`
			Number      int    `json:"number"`
			PullRequest struct {
				Head struct {
					Ref  string `json:"ref"`
					Sha  string `json:"sha"`
					Repo struct {
						FullName string `json:"full_name"`
					} `json:"repo"`
				} `json:"head"`
			} `json:"pull_request"`
			Repository struct {
				Id       int64  `json:"id"`
				FullName string `json:"full_name"`
			} `json:"repository"`
			Installation struct {
				Id int64 `json:"id"`
			} `json:"installation"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return
		}
		installationId := strconv.FormatInt(payload.Installation.Id, 10)
		if installationId == "0" {
			http.Error(w, "missing installation.id", http.StatusBadRequest)
			return
		}
		if payload.Repository.Id == 0 {
			http.Error(w, "missing repository.id", http.StatusBadRequest)
			return
		}
		if payload.Number <= 0 {
			http.Error(w, "missing pull_request number", http.StatusBadRequest)
			return
		}

		switch payload.Action {
		case "opened", "synchronize", "reopened":
		case "closed":
			prNumber := payload.Number
			repoFullName := payload.Repository.FullName
			previews, err := app.Store.GetPreviewsByRepoPR(payload.Repository.Id, prNumber)
			if err != nil {
				slog.Error("preview cleanup: lookup failed", "repo_id", payload.Repository.Id, "pr", prNumber, "err", err)
				http.Error(w, "lookup failed", http.StatusInternalServerError)
				return
			}
			go app.cleanupPRPreviews(installationId, payload.Repository.Id, repoFullName, prNumber, previews)
			w.WriteHeader(http.StatusOK)
			return
		default:
			slog.Info("unhandled pull_request action", "action", payload.Action, "pr", payload.Number)
			w.WriteHeader(http.StatusOK)
			return
		}

		services, err := app.Store.GetPreviewSourcesByRepoId(payload.Repository.Id)
		if err != nil {
			slog.Error("preview deploy: lookup failed", "repo_id", payload.Repository.Id, "err", err)
			http.Error(w, "lookup failed", http.StatusInternalServerError)
			return
		}
		if len(services) == 0 {
			slog.Info("preview deploy: no services for repo", "repo_id", payload.Repository.Id, "repo", payload.Repository.FullName)
			if token, _ := app.Github.GetInstallationToken(r.Context(), installationId); token != "" {
				bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				app.postPreviewNoticeAsMain(bg, token, payload.Repository.FullName, payload.Repository.Id, payload.Number)
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		conn, err := app.Store.GetGithubConnectionByInstallationId(installationId)
		if err != nil {
			slog.Warn("preview deploy: unknown installation", "installation_id", installationId, "repo_id", payload.Repository.Id, "err", err)
			http.Error(w, "unknown installation", http.StatusForbidden)
			return
		}
		authorized := false
		for _, svc := range services {
			if svc.GithubConnectionId == conn.Id {
				authorized = true
				break
			}
		}
		if !authorized {
			slog.Warn("preview deploy: installation not authorized for repo services", "installation_id", installationId, "repo_id", payload.Repository.Id)
			if token, _ := app.Github.GetInstallationToken(r.Context(), installationId); token != "" {
				bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				app.postPreviewNoticeAsMain(bg, token, payload.Repository.FullName, payload.Repository.Id, payload.Number)
			}
			http.Error(w, "installation not authorized for this repo", http.StatusForbidden)
			return
		}

		headRepo := strings.TrimSpace(payload.PullRequest.Head.Repo.FullName)
		if util.IsForkPR(headRepo, payload.Repository.FullName) {
			slog.Warn("preview deploy: skipping fork or unknown-head PR", "repo_id", payload.Repository.Id, "head_repo", headRepo, "pr", payload.Number)
			if token, _ := app.Github.GetInstallationToken(r.Context(), installationId); token != "" {
				bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				app.postPreviewForkNotice(bg, token, payload.Repository.FullName, payload.Repository.Id, payload.Number)
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		headCloneURL, err := util.GithubCloneURL(headRepo)
		if err != nil {
			slog.Warn("preview deploy: invalid head repo", "repo_id", payload.Repository.Id, "head_repo", headRepo, "err", err)
			http.Error(w, "invalid head repository", http.StatusBadRequest)
			return
		}
		headRef := strings.TrimSpace(payload.PullRequest.Head.Ref)
		headSHA := strings.TrimSpace(payload.PullRequest.Head.Sha)

		accessToken, _ := app.Github.GetInstallationToken(r.Context(), installationId)

		prNumber := payload.Number
		repoFullName := payload.Repository.FullName
		if repoFullName == "" {
			repoFullName = strings.TrimSpace(payload.PullRequest.Head.Repo.FullName)
		}
		app.deployPreviews(arrival, servicesOfConnection(services, conn.Id), pullRequest{
			Number:         prNumber,
			RepoId:         payload.Repository.Id,
			Repo:           repoFullName,
			InstallationId: conn.InstallationId,
			Token:          accessToken,
			HeadCloneURL:   headCloneURL,
			HeadRef:        headRef,
			HeadSHA:        headSHA,
		})
		w.WriteHeader(http.StatusOK)
		return

	case "issue_comment":
		var cpayload struct {
			Action string `json:"action"`
			Issue  struct {
				Number      int `json:"number"`
				PullRequest *struct {
					URL string `json:"url"`
				} `json:"pull_request"`
			} `json:"issue"`
			Comment struct {
				Id   int64  `json:"id"`
				Body string `json:"body"`
			} `json:"comment"`
			Sender struct {
				Type string `json:"type"`
			} `json:"sender"`
			Repository struct {
				Id       int64  `json:"id"`
				FullName string `json:"full_name"`
			} `json:"repository"`
			Installation struct {
				Id int64 `json:"id"`
			} `json:"installation"`
		}
		if err := json.Unmarshal(body, &cpayload); err != nil {
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return
		}
		if cpayload.Action != "edited" || cpayload.Issue.PullRequest == nil {
			w.WriteHeader(http.StatusOK)
			return
		}
		if cpayload.Sender.Type == "Bot" {
			w.WriteHeader(http.StatusOK)
			return
		}
		cInstallationId := strconv.FormatInt(cpayload.Installation.Id, 10)
		if cInstallationId == "0" || cpayload.Repository.Id == 0 || cpayload.Issue.Number <= 0 {
			http.Error(w, "missing installation/repository/issue", http.StatusBadRequest)
			return
		}
		ctoken, _ := app.Github.GetInstallationToken(r.Context(), cInstallationId)
		if ctoken == "" {
			slog.Warn("preview retry: no token", "installation_id", cInstallationId)
			http.Error(w, "no token", http.StatusInternalServerError)
			return
		}
		marker := previewMarker(cpayload.Repository.Id, cpayload.Issue.Number)
		found, err := app.Github.FindPRCommentByMarker(r.Context(), ctoken, cpayload.Repository.FullName, cpayload.Issue.Number, marker)
		if err != nil {
			slog.Warn("preview retry: comment lookup failed", "repo", cpayload.Repository.FullName, "pr", cpayload.Issue.Number, "err", err)
			http.Error(w, "comment lookup failed", http.StatusBadGateway)
			return
		}
		if found == 0 || found != cpayload.Comment.Id {
			w.WriteHeader(http.StatusOK)
			return
		}
		if !strings.Contains(strings.ToLower(cpayload.Comment.Body), "- [x]") {
			w.WriteHeader(http.StatusOK)
			return
		}
		slog.Info("preview: retry checkbox checked", "repo", cpayload.Repository.FullName, "pr", cpayload.Issue.Number)
		cconn, cerr := app.Store.GetGithubConnectionByInstallationId(cInstallationId)
		if cerr != nil {
			slog.Warn("preview retry: unknown installation", "installation_id", cInstallationId, "err", cerr)
			http.Error(w, "unknown installation", http.StatusForbidden)
			return
		}
		cservices, cerr := app.Store.GetPreviewSourcesByRepoId(cpayload.Repository.Id)
		if cerr != nil {
			slog.Info("preview retry: lookup failed", "repo_id", cpayload.Repository.Id, "err", cerr)
			http.Error(w, "lookup failed", http.StatusInternalServerError)
			return
		}
		if len(cservices) == 0 {
			slog.Info("preview retry: no services for repo", "repo_id", cpayload.Repository.Id)
			bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			app.postPreviewNoticeAsMain(bg, ctoken, cpayload.Repository.FullName, cpayload.Repository.Id, cpayload.Issue.Number)
			w.WriteHeader(http.StatusOK)
			return
		}
		cheadSHA, cheadRef, cheadRepo := app.fetchPRHead(r.Context(), ctoken, cpayload.Repository.FullName, cpayload.Issue.Number)
		if util.IsForkPR(cheadRepo, cpayload.Repository.FullName) {
			slog.Warn("preview retry: skipping fork or unknown-head PR", "repo_id", cpayload.Repository.Id, "head_repo", cheadRepo, "pr", cpayload.Issue.Number)
			w.WriteHeader(http.StatusOK)
			return
		}
		cheadCloneURL, cerr := util.GithubCloneURL(cheadRepo)
		if cerr != nil {
			slog.Warn("preview retry: invalid head repo", "repo_id", cpayload.Repository.Id, "head_repo", cheadRepo, "err", cerr)
			http.Error(w, "invalid head repository", http.StatusBadRequest)
			return
		}
		app.deployPreviews(arrival, servicesOfConnection(cservices, cconn.Id), pullRequest{
			Number:         cpayload.Issue.Number,
			RepoId:         cpayload.Repository.Id,
			Repo:           cpayload.Repository.FullName,
			InstallationId: cconn.InstallationId,
			Token:          ctoken,
			HeadCloneURL:   cheadCloneURL,
			HeadRef:        cheadRef,
			HeadSHA:        cheadSHA,
		})
		w.WriteHeader(http.StatusOK)
		return

	default:
		slog.Info("unhandled github event", "event", eventType)
		w.WriteHeader(http.StatusOK)
		return
	}
}

func servicesOfConnection(services []store.GithubServicesTable, connectionId string) []store.GithubServicesTable {
	kept := make([]store.GithubServicesTable, 0, len(services))
	for _, svc := range services {
		if svc.GithubConnectionId == connectionId {
			kept = append(kept, svc)
		}
	}
	return kept
}

const previewRetryBox = "\n\n- [ ] 🔄 Retry preview — check this box to rebuild"

var (
	previewErrMu sync.Mutex
	previewErrs  = map[string]string{}
)

func previewErrKey(repoId int64, prNumber int, serviceId string) string {
	return strconv.FormatInt(repoId, 10) + ":" + strconv.Itoa(prNumber) + ":" + serviceId
}

func recordPreviewError(repoId int64, prNumber int, serviceId, errText string) {
	if strings.TrimSpace(errText) == "" {
		return
	}
	previewErrMu.Lock()
	defer previewErrMu.Unlock()
	previewErrs[previewErrKey(repoId, prNumber, serviceId)] = truncateError(errText, 2000)
}

func clearPreviewError(repoId int64, prNumber int, serviceId string) {
	previewErrMu.Lock()
	defer previewErrMu.Unlock()
	delete(previewErrs, previewErrKey(repoId, prNumber, serviceId))
}

func snapshotPreviewErrors(repoId int64, prNumber int, services []store.GithubServicesTable) map[string]string {
	previewErrMu.Lock()
	defer previewErrMu.Unlock()
	out := make(map[string]string, len(services))
	for _, svc := range services {
		if msg, ok := previewErrs[previewErrKey(repoId, prNumber, svc.Id)]; ok {
			out[svc.Id] = msg
		}
	}
	return out
}

var (
	previewCommentMu    sync.Mutex
	previewCommentLocks = map[string]*sync.Mutex{}
)

func previewCommentLock(repoId int64, prNumber int) *sync.Mutex {
	key := strconv.FormatInt(repoId, 10) + ":" + strconv.Itoa(prNumber)
	previewCommentMu.Lock()
	defer previewCommentMu.Unlock()
	if m, ok := previewCommentLocks[key]; ok {
		return m
	}
	m := &sync.Mutex{}
	previewCommentLocks[key] = m
	return m
}

func previewMarker(repoId int64, prNumber int) string {
	return fmt.Sprintf("<!-- tysoncloud-preview-pr:%d:%d -->", repoId, prNumber)
}

func previewStatusEmoji(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running":
		return "✅"
	case "failed":
		return "❌"
	case "building", "deploying", "pending":
		return "🏗️"
	case "torn_down":
		return "🧹"
	default:
		return "🏗️"
	}
}

type previewCommentLine struct {
	ServiceID string
	Name      string
	Hostname  string
	Status    string
	Private   bool
}

func renderPreviewMainComment(marker, repoFullName string, prNumber int, sha string, lines []previewCommentLine, errs map[string]string) string {
	var b strings.Builder
	b.WriteString(marker + "\n")
	b.WriteString(fmt.Sprintf("## TYSONCLOUD preview — PR #%d\n\n", prNumber))
	if len(lines) == 0 {
		b.WriteString("No preview services tracked yet.\n")
		b.WriteString(previewRetryBox)
		return b.String()
	}
	short := util.ShortSHA(sha)
	for _, l := range lines {
		name := l.Name
		host := strings.TrimSpace(l.Hostname)
		if _, failed := errs[l.ServiceID]; failed {
			fmt.Fprintf(&b, "- %s `%s` failed (`%s`).\n", previewStatusEmoji("failed"), name, short)
			if host != "" {
				fmt.Fprintf(&b, "  `%s`\n", host)
			}
			if msg := truncateError(errs[l.ServiceID], 500); msg != "" {
				b.WriteString("  ```\n  " + strings.ReplaceAll(msg, "\n", "\n  ") + "\n  ```\n")
			}
			continue
		}
		if l.Private {
			fmt.Fprintf(&b, "- %s `%s` (`%s`): private\n", previewStatusEmoji(l.Status), name, short)
			continue
		}
		url := "https://" + host
		fmt.Fprintf(&b, "- %s `%s` (`%s`): %s\n", previewStatusEmoji(l.Status), name, short, url)
		if host != "" {
			fmt.Fprintf(&b, "  `%s`\n", host)
		}
	}
	b.WriteString(previewRetryBox)
	return b.String()
}

func renderPreviewUnlinkedComment(marker string, repoFullName string, prNumber int) string {
	return fmt.Sprintf("%s\n## TYSONCLOUD preview — PR #%d\n\nThis repo is not associated with any TYSONCLOUD environment that previews copy, so no preview was created. Create a GitHub service for this repo in a project to enable previews.%s", marker, prNumber, previewRetryBox)
}

func renderPreviewForkComment(marker string, prNumber int) string {
	return fmt.Sprintf("%s\n## TYSONCLOUD preview — PR #%d\n\nThis PR comes from a fork, so no preview was created. Previews build with the project's environment variables, which are never shared with fork PRs. Push the branch to this repository to get a preview.", marker, prNumber)
}

func renderPreviewTornDownComment(marker string, prNumber int) string {
	return fmt.Sprintf("%s\n## TYSONCLOUD preview — PR #%d\n\nPreview environment(s) for PR #%d have been torn down.", marker, prNumber, prNumber)
}

func truncateError(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		s = s[:max] + "…"
	}
	return s
}

func (app *Application) upsertPreviewMainComment(ctx context.Context, token string, pr pullRequest) {
	repoFullName, repoId, prNumber := pr.Repo, pr.RepoId, pr.Number
	if token == "" || repoFullName == "" {
		return
	}
	lock := previewCommentLock(repoId, prNumber)
	lock.Lock()
	defer lock.Unlock()
	services, err := app.Store.GetPreviewServicesByRepoPR(repoId, prNumber)
	if err != nil {
		slog.Warn("preview comment: services lookup failed", "repo", repoFullName, "pr", prNumber, "err", err)
		return
	}
	if len(services) == 0 {
		return
	}
	lines := make([]previewCommentLine, 0, len(services))
	for _, svc := range services {
		line := previewCommentLine{ServiceID: svc.Id, Name: svc.Name, Status: svc.Status, Private: !svc.Public}
		if svc.Public {
			line.Hostname = svc.PublicDomain
		}
		lines = append(lines, line)
	}
	marker := previewMarker(repoId, prNumber)
	body := renderPreviewMainComment(marker, repoFullName, prNumber, pr.HeadSHA, lines, snapshotPreviewErrors(repoId, prNumber, services))
	app.patchPreviewMainComment(ctx, token, repoFullName, repoId, prNumber, marker, body)
}

func (app *Application) patchPreviewMainComment(ctx context.Context, token, repoFullName string, repoId int64, prNumber int, marker, body string) {
	found, err := app.updatePreviewComment(ctx, token, repoFullName, repoId, prNumber, marker, body)
	if err == nil && !found {
		var id int64
		if id, err = app.Github.PostPRComment(ctx, token, repoFullName, prNumber, body); err == nil {
			app.savePreviewCommentID(repoId, prNumber, id)
		}
	}
	if err != nil {
		slog.Warn("preview: failed to write live comment", "repo", repoFullName, "pr", prNumber, "err", err)
	}
}

func (app *Application) postPreviewNoticeAsMain(ctx context.Context, token, repoFullName string, repoId int64, prNumber int) {
	app.postPreviewNotice(ctx, token, repoFullName, repoId, prNumber, "unlinked", func(marker string) string {
		return renderPreviewUnlinkedComment(marker, repoFullName, prNumber)
	})
}

func (app *Application) postPreviewForkNotice(ctx context.Context, token, repoFullName string, repoId int64, prNumber int) {
	app.postPreviewNotice(ctx, token, repoFullName, repoId, prNumber, "fork", func(marker string) string {
		return renderPreviewForkComment(marker, prNumber)
	})
}

func (app *Application) postPreviewNotice(ctx context.Context, token, repoFullName string, repoId int64, prNumber int, kind string, render func(marker string) string) {
	if token == "" || repoFullName == "" {
		return
	}
	lock := previewCommentLock(repoId, prNumber)
	lock.Lock()
	defer lock.Unlock()
	marker := previewMarker(repoId, prNumber)
	id, err := app.Github.FindPRCommentByMarker(ctx, token, repoFullName, prNumber, marker)
	if err != nil {
		slog.Warn("preview: comment lookup failed", "repo", repoFullName, "pr", prNumber, "err", err)
		return
	}
	if id == 0 {
		if id, err = app.Github.PostPRComment(ctx, token, repoFullName, prNumber, render(marker)); err != nil {
			slog.Warn("preview: failed to post "+kind+" notice", "repo", repoFullName, "pr", prNumber, "err", err)
			return
		}
	}
	app.savePreviewCommentID(repoId, prNumber, id)
}

func (app *Application) markPreviewTornDown(ctx context.Context, token string, repoId int64, repoFullName string, prNumber int) {
	if token == "" || repoFullName == "" {
		return
	}
	lock := previewCommentLock(repoId, prNumber)
	lock.Lock()
	defer lock.Unlock()
	marker := previewMarker(repoId, prNumber)
	if _, err := app.updatePreviewComment(ctx, token, repoFullName, repoId, prNumber, marker, renderPreviewTornDownComment(marker, prNumber)); err != nil {
		slog.Warn("preview: failed to update torn-down comment", "repo", repoFullName, "pr", prNumber, "err", err)
	}
}

func (app *Application) fetchPRHead(ctx context.Context, installationToken, repoFullName string, prNumber int) (sha, ref, headRepo string) {
	if installationToken == "" || strings.TrimSpace(repoFullName) == "" || prNumber <= 0 {
		return "", "", ""
	}
	url := fmt.Sprintf("https://api.github.com/repos/%s/pulls/%d", strings.TrimSpace(repoFullName), prNumber)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", "", ""
	}
	req.Header.Set("Authorization", "Bearer "+installationToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Warn("preview retry: failed to fetch PR head", "repo", repoFullName, "pr", prNumber, "err", err)
		return "", "", ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		slog.Warn("preview retry: PR head lookup failed", "repo", repoFullName, "pr", prNumber, "status", resp.StatusCode, "body", string(body))
		return "", "", ""
	}
	var out struct {
		Head struct {
			Ref  string `json:"ref"`
			Sha  string `json:"sha"`
			Repo struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"head"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", "", ""
	}
	return strings.TrimSpace(out.Head.Sha), strings.TrimSpace(out.Head.Ref), strings.TrimSpace(out.Head.Repo.FullName)
}

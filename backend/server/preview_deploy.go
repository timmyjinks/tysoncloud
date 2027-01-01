package server

import (
	"context"
	"fmt"
	"github.com/timmyjinks/tysoncloud/buildclaim"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/github"
	"github.com/timmyjinks/tysoncloud/store"
	"github.com/timmyjinks/tysoncloud/util"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

type pullRequest struct {
	Number         int
	RepoId         int64
	Repo           string
	InstallationId int64
	Token          string
	HeadCloneURL   string
	HeadRef        string
	HeadSHA        string
}

func (app *Application) deployPreviews(arrival uint64, sources []store.GithubServicesTable, pr pullRequest) {
	byProject := map[string]map[string]*buildclaim.Claim{}
	for _, source := range sources {
		if byProject[source.ProjectId] == nil {
			byProject[source.ProjectId] = map[string]*buildclaim.Claim{}
		}
		byProject[source.ProjectId][source.Id] = app.claims.Claim(fmt.Sprintf("pr-%d:%s", pr.Number, source.Id), arrival)
	}
	for projectId, claims := range byProject {
		go app.deployProjectPreview(projectId, claims, pr)
	}
}

type previewBuild struct {
	copyOf[store.GithubServicesTable]
	claim *buildclaim.Claim
}

func (app *Application) deployProjectPreview(projectId string, claims map[string]*buildclaim.Claim, pr pullRequest) {
	defer func() {
		for _, claim := range claims {
			claim.Release()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	log := slog.With("project_id", projectId, "pr", pr.Number)

	ownerId, err := app.Store.GetProjectOwnerId(projectId)
	if err != nil {
		log.Error("preview: owner lookup failed", "err", err)
		return
	}
	base, err := app.Store.GetPreviewBase(projectId)
	if err != nil {
		log.Error("preview: base environment lookup failed", "err", err)
		return
	}
	preview, err := app.Store.EnsurePreviewEnvironment(projectId, pr.Number)
	if err != nil {
		log.Error("preview: couldn't create the environment", "err", err)
		return
	}
	copied, err := app.copyRows(ownerId, base, preview, nil)
	if err != nil {
		log.Error("preview: some resources couldn't be copied", "err", err)
	}

	var builds []previewBuild
	for _, g := range copied.github {
		claim, ok := claims[g.source.Id]
		if !ok {
			continue
		}
		if !claim.IfCurrent(func() {
			clearPreviewError(pr.RepoId, pr.Number, g.copy.Id)
			app.setResourceStatus("github_service", g.copy.Id, "building")
		}) {
			app.logSupersededPreview(g.copy.Id, pr)
			continue
		}
		builds = append(builds, previewBuild{g, claim})
	}
	app.refreshPreviewComment(ctx, pr)

	fail := func(step string, err error) {
		for _, build := range builds {
			app.failPreview(ctx, build.claim, pr, build.copy.Id, step, err)
		}
	}
	if err := app.Deploy.CreateProject(ctx, preview.Namespace); err != nil {
		fail("namespace", err)
		return
	}
	app.createCopiedDatabases(ctx, copied)
	rewriter, err := app.envRewriter(ctx, copied)
	if err != nil {
		fail("variables", err)
		return
	}
	for _, build := range builds {
		delete(claims, build.source.Id)
		go app.deployPRPreview(build, rewriter, pr)
	}

	for _, s := range copied.services {
		app.deployPreviewCopy(ctx, s.source.Resource(), s.copy.Resource(), rewriter, s.copy.Image)
	}
	for _, g := range copied.github {
		if g.source.RepoId == pr.RepoId {
			continue
		}
		image, err := app.Deploy.DeployedImage(ctx, deploy.Service{Namespace: g.source.Namespace, Name: g.source.ResourceName})
		if err != nil || image == "" {
			log.Warn("preview: github service has no image to copy", "service_id", g.source.Id, "err", err)
			app.setResourceStatus("github_service", g.copy.Id, "failed")
			continue
		}
		if app.deployPreviewCopy(ctx, g.source.Resource(), g.copy.Resource(), rewriter, image) {
			if err := app.Store.SetGithubServiceCommit(g.copy.Id, g.source.CommitSHA); err != nil {
				log.Warn("preview: couldn't record the commit", "copy_id", g.copy.Id, "err", err)
			}
		}
	}
}

func (app *Application) deployPreviewCopy(ctx context.Context, source, copy store.EnvironmentResource, rewriter *strings.Replacer, image string) bool {
	env, err := app.previewEnv(ctx, source, copy, rewriter)
	if err == nil {
		app.setResourceStatus(copy.Type, copy.Id, "pending")
		err = app.Deploy.CreateService(ctx, deploy.Service{
			Namespace: copy.Namespace,
			Name:      copy.ResourceName,
			Hostname:  copy.PublicDomain,
			Port:      copy.Port,
			Image:     image,
			Env:       env,
		}, app.visibility(copy.Type, copy.Id))
	}
	if err != nil {
		slog.Warn("preview: deploy failed", "type", copy.Type, "copy_id", copy.Id, "err", err)
		app.setResourceStatus(copy.Type, copy.Id, "failed")
		return false
	}
	return true
}

// previewEnv is the source's variables, overridden by the ones the preview
// already has, so edits made in a preview survive new commits. The rewriter
// applies to both, since older previews still have production's addresses.
func (app *Application) previewEnv(ctx context.Context, source, copy store.EnvironmentResource, rewriter *strings.Replacer) (map[string][]byte, error) {
	base, err := app.Deploy.GetServiceEnv(ctx, deploy.Service{Namespace: source.Namespace, Name: source.ResourceName})
	if err != nil {
		return nil, err
	}
	live, err := app.Deploy.GetServiceEnv(ctx, deploy.Service{Namespace: copy.Namespace, Name: copy.ResourceName})
	if err != nil {
		return nil, err
	}
	env := util.MergePreviewServiceEnv(base, live, previewURL(copy))
	for k, v := range env {
		env[k] = []byte(rewriter.Replace(string(v)))
	}
	return env, nil
}

func previewURL(copy store.EnvironmentResource) string {
	if !copy.Public || copy.PublicDomain == "" {
		return ""
	}
	return "https://" + copy.PublicDomain
}

func (app *Application) setResourceStatus(resourceType, id, status string) {
	var err error
	if resourceType == "service" {
		_, err = app.Store.UpdateServiceStatusById(id, status)
	} else {
		_, err = app.Store.UpdateGithubServiceStatusById(id, status)
	}
	if err != nil {
		slog.Warn("preview: status update failed", "copy_id", id, "status", status, "err", err)
	}
}

func (app *Application) refreshPreviewComment(ctx context.Context, pr pullRequest) {
	if pr.Repo == "" {
		return
	}
	token := pr.Token
	if token == "" {
		token, _ = app.Github.GetInstallationToken(ctx, strconv.FormatInt(pr.InstallationId, 10))
	}
	app.upsertPreviewMainComment(ctx, token, pr)
}

func (app *Application) logSupersededPreview(copyId string, pr pullRequest) {
	slog.Info("preview: superseded", "copy_id", copyId, "pr", pr.Number, "sha", pr.HeadSHA)
	app.Github.AppendBuildLog(copyId, `[state] superseded: a newer commit replaced the build of `+util.ShortSHA(pr.HeadSHA))
}

func (app *Application) failPreview(ctx context.Context, claim *buildclaim.Claim, pr pullRequest, copyId, step string, err error) {
	if !claim.IfCurrent(func() {
		slog.Error("preview: "+step+" failed", "copy_id", copyId, "pr", pr.Number, "infra", github.IsInfraBuildError(err), "err", err)
		app.Github.AppendBuildLog(copyId, `[state] preview `+step+` failed: `+err.Error())
		recordPreviewError(pr.RepoId, pr.Number, copyId, err.Error())
		app.setResourceStatus("github_service", copyId, "failed")
	}) {
		app.logSupersededPreview(copyId, pr)
		return
	}
	app.refreshPreviewComment(ctx, pr)
}

// deployPRPreview builds one service from the pull request's head.
func (app *Application) deployPRPreview(build previewBuild, rewriter *strings.Replacer, pr pullRequest) {
	defer build.claim.Release()
	ctx, cancel := context.WithTimeout(context.Background(), buildTimeout)
	defer cancel()
	buildCtx, cancelBuild := build.claim.BuildContext(ctx)
	defer cancelBuild()
	source, copy := build.source, build.copy
	id := copy.Id
	logFn := func(line string) {
		if !build.claim.Superseded() {
			app.Github.AppendBuildLog(id, line)
		}
	}
	fail := func(step string, err error) {
		app.failPreview(buildCtx, build.claim, pr, id, step, err)
	}

	rootDir, err := util.SanitizeRootDir(source.RootDir)
	if err != nil {
		fail("root directory", err)
		return
	}
	env, err := app.previewEnv(buildCtx, source.Resource(), copy.Resource(), rewriter)
	if err != nil {
		fail("variables", err)
		return
	}
	token := pr.Token
	if token == "" {
		token, _ = app.Github.GetInstallationToken(buildCtx, strconv.FormatInt(pr.InstallationId, 10))
	}

	logFn(fmt.Sprintf(`[state] building preview pr=%d sha=%s service=%s root_dir=%s namespace=%s port=%d`, pr.Number, util.ShortSHA(pr.HeadSHA), source.Name, rootDir, copy.Namespace, copy.Port))
	built, err := app.buildImage(buildCtx, github.BuildRequest{
		CloneURL: pr.HeadCloneURL,
		Token:    token,
		RootDir:  rootDir,
		Branch:   pr.HeadRef,
		Commit:   pr.HeadSHA,
		ImageTag: app.Github.RegistryTag(app.Github.RegistryURL(), source.ResourceName, fmt.Sprintf("pr-%d-%s", pr.Number, util.ShortSHA(pr.HeadSHA))),
		Env:      env,
		Log:      logFn,
	})
	if err != nil {
		fail("build", err)
		return
	}

	gone := false
	if !build.claim.IfCurrent(func() {
		// The pull request may have been closed, or the port edited, during the build.
		if copy, err = app.Store.GetGithubServiceById(id); err != nil {
			slog.Info("preview: gone after its build", "copy_id", id, "pr", pr.Number, "err", err)
			gone = true
			return
		}
		app.setResourceStatus("github_service", id, "pending")
		app.refreshPreviewComment(buildCtx, pr)
		logFn(`[state] deploying preview image=` + built.Image)
		if err = app.Deploy.CreateService(ctx, deploy.Service{
			Namespace: copy.Namespace,
			Name:      copy.ResourceName,
			Hostname:  copy.PublicDomain,
			Port:      copy.Port,
			Image:     built.Image,
			Env:       env,
		}, app.githubServiceVisibility(id)); err != nil {
			return
		}
		if err := app.Store.SetGithubServiceCommit(id, built.Commit); err != nil {
			slog.Error("preview: failed to record the deployed commit", "copy_id", id, "err", err)
		}
	}) {
		app.logSupersededPreview(id, pr)
		return
	}
	if gone {
		return
	}
	if err != nil {
		fail("deploy", err)
		return
	}
	logFn(`[state] preview rollout started url=` + previewURL(copy.Resource()) + ` image=` + built.Image)

	followStatus(buildCtx, func() (string, error) {
		current, err := app.Store.GetGithubServiceById(id)
		return current.Status, err
	}, func() { app.refreshPreviewComment(buildCtx, pr) })
}

// deleteEnvironment deletes the namespace first, so that if it fails the
// environment is still there to delete again.
func (app *Application) deleteEnvironment(ctx context.Context, environment store.EnvironmentsTable) error {
	if err := app.Deploy.DeleteProject(ctx, environment.Namespace); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return app.Store.DeleteEnvironment(environment.ProjectId, environment.Id)
}

func (app *Application) cleanupPRPreviews(installationId string, repoId int64, repoFullName string, prNumber int, previews []store.EnvironmentsTable) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, preview := range previews {
		if err := app.deleteEnvironment(ctx, preview); err != nil {
			slog.Error("preview cleanup: delete failed", "environment_id", preview.Id, "namespace", preview.Namespace, "pr", prNumber, "err", err)
			continue
		}
		slog.Info("preview cleanup: deleted", "environment_id", preview.Id, "namespace", preview.Namespace, "pr", prNumber)
	}
	if token, err := app.Github.GetInstallationToken(ctx, installationId); err == nil && token != "" && repoFullName != "" {
		app.markPreviewTornDown(ctx, token, repoId, repoFullName, prNumber)
	}
	if err := app.Store.DeletePreviewComment(repoId, prNumber); err != nil {
		slog.Warn("preview: failed to forget comment", "repo_id", repoId, "pr", prNumber, "err", err)
	}
}

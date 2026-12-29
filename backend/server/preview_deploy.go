package server

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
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

// deployPreviews starts a preview in each project that sources, the
// repository's services, belong to.
func (app *Application) deployPreviews(sources []store.GithubServicesTable, pr pullRequest) {
	byProject := map[string][]store.GithubServicesTable{}
	for _, source := range sources {
		byProject[source.ProjectId] = append(byProject[source.ProjectId], source)
	}
	for projectId, sources := range byProject {
		go app.deployProjectPreview(projectId, sources, pr)
	}
}

type previewBuild struct{ source, copy store.GithubServicesTable }

// deployProjectPreview copies the environment that the project's previews start
// from, then builds sources from the pull request.
func (app *Application) deployProjectPreview(projectId string, sources []store.GithubServicesTable, pr pullRequest) {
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

	builds := make([]previewBuild, 0, len(sources))
	for _, source := range sources {
		copy, err := app.Store.EnsureGithubServiceCopy(ownerId, source, preview.Id)
		if err != nil {
			log.Error("preview: github service copy failed", "service_id", source.Id, "err", err)
			continue
		}
		clearPreviewError(pr.RepoId, pr.Number, copy.Id)
		app.setPreviewStatus("github_service", copy.Id, "building")
		builds = append(builds, previewBuild{source, copy})
	}
	app.refreshPreviewComment(ctx, pr)

	if err := app.Deploy.CreateProject(ctx, preview.Namespace); err != nil {
		log.Error("preview: namespace setup failed", "namespace", preview.Namespace, "err", err)
		for _, build := range builds {
			app.failPreview(ctx, pr, build.copy.Id, "namespace", err)
		}
		return
	}
	app.fillPreview(ctx, ownerId, base, preview, pr.RepoId)

	for _, build := range builds {
		go app.deployPRPreview(build, pr)
	}
}

// fillPreview copies everything the pull request doesn't build: image services,
// services from other repositories, and empty databases.
func (app *Application) fillPreview(ctx context.Context, ownerId string, base, preview store.EnvironmentsTable, excludeRepoId int64) {
	log := slog.With("project_id", preview.ProjectId, "environment_id", preview.Id)

	services, err := app.Store.GetServices(base.Id)
	if err != nil {
		log.Warn("preview copy: services lookup failed", "err", err)
	}
	for _, source := range services {
		copy, err := app.Store.EnsureServiceCopy(ownerId, source, preview.Id)
		if err != nil {
			log.Warn("preview copy: service copy failed", "service_id", source.Id, "err", err)
			continue
		}
		app.deployPreviewCopy(ctx, source.Resource(), copy.Resource(), source.Image)
	}

	githubServices, err := app.Store.GetGithubServices(base.Id)
	if err != nil {
		log.Warn("preview copy: github services lookup failed", "err", err)
	}
	for _, source := range githubServices {
		if source.RepoId == excludeRepoId {
			continue
		}
		copy, err := app.Store.EnsureGithubServiceCopy(ownerId, source, preview.Id)
		if err != nil {
			log.Warn("preview copy: github service copy failed", "service_id", source.Id, "err", err)
			continue
		}
		image, err := app.Deploy.DeployedImage(ctx, deploy.Service{Namespace: source.Namespace, Name: source.ResourceName})
		if err != nil || image == "" {
			log.Warn("preview copy: github service has no image to copy", "service_id", source.Id, "err", err)
			app.setPreviewStatus("github_service", copy.Id, "failed")
			continue
		}
		if app.deployPreviewCopy(ctx, source.Resource(), copy.Resource(), image) {
			if err := app.Store.SetGithubServiceCommit(copy.Id, source.CommitSHA); err != nil {
				log.Warn("preview copy: couldn't record the commit", "copy_id", copy.Id, "err", err)
			}
		}
	}

	databases, err := app.Store.GetDatabases(base.Id)
	if err != nil {
		log.Warn("preview copy: databases lookup failed", "err", err)
	}
	for _, source := range databases {
		copy, err := app.Store.EnsureDatabaseCopy(ownerId, source, preview.Id)
		if err != nil {
			log.Warn("preview copy: database copy failed", "database_id", source.Id, "err", err)
			continue
		}
		if err := app.Deploy.CreateDatabase(ctx, deploy.Database{
			Namespace: copy.Namespace,
			Name:      copy.ResourceName,
			Engine:    copy.Engine,
			StorageGB: copy.StorageGB,
		}); err != nil {
			log.Warn("preview copy: database setup failed", "copy_id", copy.Id, "err", err)
		}
	}
}

func (app *Application) deployPreviewCopy(ctx context.Context, source, copy store.EnvironmentResource, image string) bool {
	env, err := app.previewEnv(ctx, source, copy)
	if err == nil {
		app.setPreviewStatus(copy.Type, copy.Id, "pending")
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
		slog.Warn("preview copy: deploy failed", "type", copy.Type, "copy_id", copy.Id, "err", err)
		app.setPreviewStatus(copy.Type, copy.Id, "failed")
		return false
	}
	return true
}

// previewEnv is the source's variables, overridden by the ones the preview
// already has, so edits made in a preview survive new commits.
func (app *Application) previewEnv(ctx context.Context, source, copy store.EnvironmentResource) (map[string][]byte, error) {
	base, err := app.Deploy.GetServiceEnv(ctx, deploy.Service{Namespace: source.Namespace, Name: source.ResourceName})
	if err != nil {
		return nil, err
	}
	live, err := app.Deploy.GetServiceEnv(ctx, deploy.Service{Namespace: copy.Namespace, Name: copy.ResourceName})
	if err != nil {
		return nil, err
	}
	return util.MergePreviewServiceEnv(base, live, previewURL(copy)), nil
}

func previewURL(copy store.EnvironmentResource) string {
	if !copy.Public || copy.PublicDomain == "" {
		return ""
	}
	return "https://" + copy.PublicDomain
}

func (app *Application) setPreviewStatus(resourceType, id, status string) {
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
	app.upsertPreviewMainComment(ctx, token, pr.Repo, pr.RepoId, pr.Number)
}

func (app *Application) failPreview(ctx context.Context, pr pullRequest, copyId, step string, err error) {
	slog.Error("preview: "+step+" failed", "copy_id", copyId, "pr", pr.Number, "infra", github.IsInfraBuildError(err), "err", err)
	app.Github.AppendBuildLog(copyId, `[state] preview `+step+` failed: `+err.Error())
	recordPreviewError(pr.RepoId, pr.Number, copyId, err.Error())
	app.setPreviewStatus("github_service", copyId, "failed")
	app.refreshPreviewComment(ctx, pr)
}

// deployPRPreview builds one service from the pull request's head.
func (app *Application) deployPRPreview(build previewBuild, pr pullRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), buildTimeout)
	defer cancel()
	source, copy := build.source, build.copy
	logFn := func(line string) { app.Github.AppendBuildLog(copy.Id, line) }

	rootDir, err := util.SanitizeRootDir(source.RootDir)
	if err != nil {
		app.failPreview(ctx, pr, copy.Id, "root directory", err)
		return
	}
	env, err := app.previewEnv(ctx, source.Resource(), copy.Resource())
	if err != nil {
		app.failPreview(ctx, pr, copy.Id, "variables", err)
		return
	}
	token := pr.Token
	if token == "" {
		token, _ = app.Github.GetInstallationToken(ctx, strconv.FormatInt(pr.InstallationId, 10))
	}

	logFn(fmt.Sprintf(`[state] building preview pr=%d sha=%s service=%s root_dir=%s namespace=%s port=%d`, pr.Number, util.ShortSHA(pr.HeadSHA), source.Name, rootDir, copy.Namespace, copy.Port))
	built, err := app.buildImage(ctx, github.BuildRequest{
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
		app.failPreview(ctx, pr, copy.Id, "build", err)
		return
	}

	// The pull request may have been closed, or the port edited, during the build.
	copy, err = app.Store.GetGithubServiceById(copy.Id)
	if err != nil {
		slog.Info("preview: gone after its build", "copy_id", build.copy.Id, "pr", pr.Number, "err", err)
		return
	}
	app.setPreviewStatus("github_service", copy.Id, "pending")
	app.refreshPreviewComment(ctx, pr)
	logFn(`[state] deploying preview image=` + built.Image)
	if err := app.Deploy.CreateService(ctx, deploy.Service{
		Namespace: copy.Namespace,
		Name:      copy.ResourceName,
		Hostname:  copy.PublicDomain,
		Port:      copy.Port,
		Image:     built.Image,
		Env:       env,
	}, app.githubServiceVisibility(copy.Id)); err != nil {
		app.failPreview(ctx, pr, copy.Id, "deploy", err)
		return
	}
	if err := app.Store.SetGithubServiceCommit(copy.Id, built.Commit); err != nil {
		slog.Error("preview: failed to record the deployed commit", "copy_id", copy.Id, "err", err)
	}
	logFn(`[state] preview rollout started url=` + previewURL(copy.Resource()) + ` image=` + built.Image)

	followStatus(ctx, func() (string, error) {
		current, err := app.Store.GetGithubServiceById(copy.Id)
		return current.Status, err
	}, func() { app.refreshPreviewComment(ctx, pr) })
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
}

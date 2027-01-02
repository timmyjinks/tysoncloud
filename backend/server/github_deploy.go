package server

import (
	"context"
	"errors"
	"github.com/timmyjinks/tysoncloud/buildclaim"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/github"
	"github.com/timmyjinks/tysoncloud/store"
	"github.com/timmyjinks/tysoncloud/util"
)

const buildTimeout = 15 * time.Minute

// githubBuild says what to build for a GitHub service.
type githubBuild struct {
	InstallationId int64
	Token          string // minted from InstallationId when empty
	Branch         string
	Commit         string
	CommitRequired bool
	Tag            string            // "latest" when empty
	Env            map[string][]byte // the service's current variables when nil
	Port           int32             // changed along with the image unless 0
	Claim          *buildclaim.Claim
}

func (app *Application) buildImage(ctx context.Context, req github.BuildRequest) (github.Build, error) {
	if app.build != nil {
		return app.build(ctx, req)
	}
	return app.Github.Build(ctx, req)
}

// deployGithubService builds a service and rolls it out. The old version keeps
// running until the new one is ready, and if anything here fails. It reports
// progress through the service's status and build logs.
func (app *Application) deployGithubService(ctx context.Context, svc store.GithubServicesTable, build githubBuild) error {
	logFn := func(line string) { app.Github.AppendBuildLog(svc.Id, line) }
	setState := func(state, status string) {
		logFn(`[state] ` + state + ` service=` + svc.Id + ` repo=` + svc.RepoName + ` branch=` + build.Branch + ` commit=` + build.Commit + ` root_dir=` + svc.RootDir)
		slog.Info("github deploy state", "service_id", svc.Id, "to", state, "repo", svc.RepoName, "branch", build.Branch, "commit", build.Commit, "root_dir", svc.RootDir)
		if _, err := app.Store.UpdateGithubServiceStatusById(svc.Id, status); err != nil {
			slog.Warn("failed to update github service status", "service_id", svc.Id, "status", status, "err", err)
		}
	}
	fail := func(step string, err error) error {
		slog.Error("github deploy failed", "service_id", svc.Id, "step", step, "infra", github.IsInfraBuildError(err), "err", err)
		logFn(`[state] ` + step + ` failed: ` + err.Error())
		setState("failed", "failed")
		return err
	}

	superseded := func() error {
		slog.Info("github deploy: superseded", "service_id", svc.Id, "tag", build.Tag)
		logFn(`[state] superseded: a newer commit replaced the build of ` + build.Tag)
		return buildclaim.ErrSuperseded
	}

	defer build.Claim.Release()
	if !build.Claim.IfCurrent(func() { setState("building", "building") }) {
		return superseded()
	}
	buildCtx, cancel := build.Claim.BuildContext(ctx)
	defer cancel()
	built, env, err := app.buildGithubService(buildCtx, svc, build, func(line string) {
		if !build.Claim.Superseded() {
			logFn(line)
		}
	})

	rollOut := func() error {
		if err != nil {
			return fail("building", err)
		}
		// The build took a while, so the port or domain may have changed.
		current, err := app.Store.GetGithubServiceById(svc.Id)
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Info("github deploy: service was deleted during its build", "service_id", svc.Id)
			return err
		}
		if err != nil {
			return fail("deploying", err)
		}
		if build.Port != 0 && build.Port != current.Port {
			if current, err = app.Store.UpdateGithubServicePortById(svc.Id, build.Port); err != nil {
				return fail("deploying", err)
			}
		}
		setState("deploying", "pending")
		if err := app.Deploy.CreateService(ctx, deploy.Service{
			Namespace: current.Namespace,
			Name:      current.ResourceName,
			Hostname:  current.PublicDomain,
			Env:       env,
			Port:      current.Port,
			Image:     built.Image,
		}, app.githubServiceVisibility(svc.Id)); err != nil {
			return fail("deploying", err)
		}
		if err := app.Store.SetGithubServiceCommit(svc.Id, built.Commit); err != nil {
			slog.Error("failed to record the deployed commit", "service_id", svc.Id, "commit", built.Commit, "err", err)
		}
		logFn(`[state] rollout started image=` + built.Image + ` commit=` + built.Commit)
		return nil
	}
	var deployErr error
	if !build.Claim.IfCurrent(func() { deployErr = rollOut() }) {
		return superseded()
	}
	return deployErr
}

func (app *Application) buildGithubService(ctx context.Context, svc store.GithubServicesTable, build githubBuild, logFn func(string)) (github.Build, map[string][]byte, error) {
	cloneURL, err := util.GithubCloneURL(svc.RepoName)
	if err != nil {
		return github.Build{}, nil, err
	}
	rootDir, err := util.SanitizeRootDir(svc.RootDir)
	if err != nil {
		return github.Build{}, nil, err
	}
	token := build.Token
	if token == "" {
		if token, err = app.Github.GetInstallationToken(ctx, strconv.FormatInt(build.InstallationId, 10)); err != nil {
			return github.Build{}, nil, err
		}
	}
	env := build.Env
	if env == nil {
		current, err := app.Deploy.GetServiceEnv(ctx, deploy.Service{Namespace: svc.Namespace, Name: svc.ResourceName})
		if err != nil {
			return github.Build{}, nil, err
		}
		env = envBytes(current)
	}
	tag := build.Tag
	if tag == "" {
		tag = "latest"
	}

	built, err := app.buildImage(ctx, github.BuildRequest{
		CloneURL:       cloneURL,
		Token:          token,
		RootDir:        rootDir,
		Branch:         build.Branch,
		Commit:         build.Commit,
		CommitRequired: build.CommitRequired,
		ImageTag:       app.Github.RegistryTag(app.Github.RegistryURL(), svc.ResourceName, tag),
		Env:            env,
		Log:            logFn,
	})
	return built, env, err
}

func envBytes(env map[string]string) map[string][]byte {
	out := make(map[string][]byte, len(env))
	for k, v := range env {
		out[k] = []byte(v)
	}
	return out
}

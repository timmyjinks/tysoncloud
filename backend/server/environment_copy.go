package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/store"
)

var (
	credentialsPoll    = 2 * time.Second
	credentialsTimeout = 3 * time.Minute
)

type copyOf[T any] struct{ source, copy T }

// environmentCopy pairs the resources of an environment with their copies in
// another one.
type environmentCopy struct {
	from, to  store.EnvironmentsTable
	services  []copyOf[store.ServicesTable]
	github    []copyOf[store.GithubServicesTable]
	databases []copyOf[store.DatabasesTable]
}

// copyRows adds a copy of everything in one environment to another. It skips
// what it can't copy and returns those errors together. branches overrides the
// branch of a GitHub service, by the source's id.
func (app *Application) copyRows(ownerId string, from, to store.EnvironmentsTable, branches map[string]string) (environmentCopy, error) {
	copied := environmentCopy{from: from, to: to}
	var errs []error

	databases, err := app.Store.GetDatabases(from.Id)
	errs = append(errs, err)
	for _, source := range databases {
		copy, err := app.Store.EnsureDatabaseCopy(ownerId, source, to.Id)
		if err != nil {
			errs = append(errs, fmt.Errorf("copy database %s: %w", source.Id, err))
			continue
		}
		copied.databases = append(copied.databases, copyOf[store.DatabasesTable]{source, copy})
	}

	services, err := app.Store.GetServices(from.Id)
	errs = append(errs, err)
	for _, source := range services {
		copy, err := app.Store.EnsureServiceCopy(ownerId, source, to.Id)
		if err != nil {
			errs = append(errs, fmt.Errorf("copy service %s: %w", source.Id, err))
			continue
		}
		copied.services = append(copied.services, copyOf[store.ServicesTable]{source, copy})
	}

	githubServices, err := app.Store.GetGithubServices(from.Id)
	errs = append(errs, err)
	for _, source := range githubServices {
		wanted := source
		if branch := branches[source.Id]; branch != "" {
			wanted.Branch = branch
		}
		copy, err := app.Store.EnsureGithubServiceCopy(ownerId, wanted, to.Id)
		if err != nil {
			errs = append(errs, fmt.Errorf("copy github service %s: %w", source.Id, err))
			continue
		}
		copied.github = append(copied.github, copyOf[store.GithubServicesTable]{source, copy})
	}
	return copied, errors.Join(errs...)
}

func (app *Application) createCopiedDatabases(ctx context.Context, copied environmentCopy) {
	for _, db := range copied.databases {
		if err := app.Deploy.CreateDatabase(ctx, databaseToDeploy(db.copy)); err != nil {
			slog.Error("environment copy: database setup failed", "database_id", db.copy.Id, "namespace", db.copy.Namespace, "err", err)
		}
	}
}

func databaseToDeploy(db store.DatabasesTable) deploy.Database {
	return deploy.Database{Namespace: db.Namespace, Name: db.ResourceName, Engine: db.Engine, StorageGB: db.StorageGB}
}

// envRewriter makes variables copied from one environment point at the other:
// at its hostnames, and at its databases with their passwords. It waits for the
// databases' credentials to be created.
func (app *Application) envRewriter(ctx context.Context, copied environmentCopy) (*strings.Replacer, error) {
	pairs := map[string]string{copied.from.Namespace: copied.to.Namespace}
	for _, s := range copied.services {
		pairs[s.source.ResourceName] = s.copy.ResourceName
		pairs[s.source.PublicDomain] = s.copy.PublicDomain
	}
	for _, g := range copied.github {
		pairs[g.source.ResourceName] = g.copy.ResourceName
		pairs[g.source.PublicDomain] = g.copy.PublicDomain
	}

	ctx, cancel := context.WithTimeout(ctx, credentialsTimeout)
	defer cancel()
	for _, db := range copied.databases {
		pairs[db.source.ResourceName] = db.copy.ResourceName
		current, err := app.databasePassword(ctx, db.source)
		if err != nil {
			return nil, err
		}
		// If the new database takes too long, this stands in for its password, so
		// the old one is never copied. The next preview deploy fills it in.
		pending := "password-pending-" + db.copy.ResourceName
		password, err := app.waitForPassword(ctx, db.copy)
		if err != nil {
			slog.Error("environment copy: no credentials for the new database", "database_id", db.copy.Id, "err", err)
			password = pending
		} else {
			pairs[pending] = password
		}
		if current != "" {
			pairs[current] = password
			pairs[url.QueryEscape(current)] = url.QueryEscape(password)
		}
	}
	return newReplacer(pairs), nil
}

// newReplacer tries longer strings first, since one name can start with another.
func newReplacer(pairs map[string]string) *strings.Replacer {
	olds := make([]string, 0, len(pairs))
	for old := range pairs {
		if old != "" {
			olds = append(olds, old)
		}
	}
	sort.Slice(olds, func(i, j int) bool {
		if len(olds[i]) != len(olds[j]) {
			return len(olds[i]) > len(olds[j])
		}
		return olds[i] < olds[j]
	})
	args := make([]string, 0, 2*len(olds))
	for _, old := range olds {
		args = append(args, old, pairs[old])
	}
	return strings.NewReplacer(args...)
}

func (app *Application) databasePassword(ctx context.Context, db store.DatabasesTable) (string, error) {
	secret, err := app.Deploy.GetServiceEnv(ctx, deploy.Service{Namespace: db.Namespace, Name: db.ResourceName + "-app"})
	return secret["password"], err
}

func (app *Application) waitForPassword(ctx context.Context, db store.DatabasesTable) (string, error) {
	for {
		password, err := app.databasePassword(ctx, db)
		if password != "" {
			return password, nil
		}
		select {
		case <-ctx.Done():
			return "", errors.Join(ctx.Err(), err)
		case <-time.After(credentialsPoll):
		}
	}
}

// rewrittenEnv is the source's variables, changed by the rewriter.
func (app *Application) rewrittenEnv(ctx context.Context, source store.EnvironmentResource, rewriter *strings.Replacer) (map[string][]byte, error) {
	env, err := app.Deploy.GetServiceEnv(ctx, deploy.Service{Namespace: source.Namespace, Name: source.ResourceName})
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(env))
	for k, v := range env {
		out[k] = []byte(rewriter.Replace(v))
	}
	return out, nil
}

// deployEnvironmentCopy starts everything in a new environment: databases first
// and empty, then the services that use them.
func (app *Application) deployEnvironmentCopy(ctx context.Context, userId string, copied environmentCopy, installationId int64) {
	fail := func(copy store.EnvironmentResource, err error) {
		slog.Error("environment copy: deploy failed", "type", copy.Type, "id", copy.Id, "environment_id", copy.EnvironmentId, "err", err)
		app.setResourceStatus(copy.Type, copy.Id, "failed")
	}
	app.createCopiedDatabases(ctx, copied)
	rewriter, err := app.envRewriter(ctx, copied)
	if err != nil {
		for _, s := range copied.services {
			fail(s.copy.Resource(), err)
		}
		for _, g := range copied.github {
			fail(g.copy.Resource(), err)
		}
		return
	}

	for _, s := range copied.services {
		env, err := app.rewrittenEnv(ctx, s.source.Resource(), rewriter)
		if err == nil {
			err = app.deployNewService(ctx, userId, s.copy, env, s.source.Id)
		}
		if err != nil {
			fail(s.copy.Resource(), err)
		}
	}
	for _, g := range copied.github {
		env, err := app.rewrittenEnv(ctx, g.source.Resource(), rewriter)
		if err != nil {
			fail(g.copy.Resource(), err)
			continue
		}
		go app.buildGithubServiceFromGit(g.copy, installationId, g.copy.Branch, env)
	}
}

// deployNewService starts a service that was just copied, with an empty volume
// if the service it was copied from has one.
func (app *Application) deployNewService(ctx context.Context, userId string, copy store.ServicesTable, env map[string][]byte, sourceId string) error {
	target := deploy.Service{
		Namespace: copy.Namespace,
		Name:      copy.ResourceName,
		Hostname:  copy.PublicDomain,
		Image:     copy.Image,
		Port:      copy.Port,
		Env:       env,
	}
	if err := app.Deploy.CreateService(ctx, target, app.serviceVisibility(copy.Id)); err != nil {
		return err
	}
	volume, err := app.Store.GetVolume(sourceId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := app.Store.CreateVolume(copy.Id, userId, volume.MountPath, volume.StorageGB); err != nil {
		return err
	}
	return app.Deploy.AttachVolume(ctx, target, deploy.Volume{MountPath: volume.MountPath, StorageGB: volume.StorageGB})
}

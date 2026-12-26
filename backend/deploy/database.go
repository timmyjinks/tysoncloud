package deploy

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/timmyjinks/tysoncloud/kubernetes"
)

// statusTimeout keeps an unreachable cluster from hanging the database pages.
const statusTimeout = 5 * time.Second

var unknownDatabaseStatus = kubernetes.DatabaseStatus{
	Status: kubernetes.DatabaseUnknown,
	Reason: "Couldn't reach the cluster to check the database.",
}

// DatabaseStatus reads a database's status from the cluster. It doesn't fail:
// if the cluster can't be read the status is unknown.
func (d *DeployService) DatabaseStatus(ctx context.Context, database Database) kubernetes.DatabaseStatus {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()

	status, err := d.svc.GetPostgresStatus(ctx, kubernetes.Resource{
		Namespace: database.Namespace,
		Name:      database.Name,
	})
	if err != nil {
		slog.Error("couldn't read database status", "namespace", database.Namespace, "name", database.Name, "err", err)
		return unknownDatabaseStatus
	}
	return status
}

// DatabaseStatuses is DatabaseStatus for several databases in one namespace,
// with one request to the cluster.
func (d *DeployService) DatabaseStatuses(ctx context.Context, namespace string, names []string) map[string]kubernetes.DatabaseStatus {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()

	found, err := d.svc.ListPostgresStatuses(ctx, namespace)
	if err != nil {
		slog.Error("couldn't list database statuses", "namespace", namespace, "err", err)
	}

	statuses := make(map[string]kubernetes.DatabaseStatus, len(names))
	for _, name := range names {
		status, ok := found[name]
		switch {
		case err != nil:
			status = unknownDatabaseStatus
		case !ok:
			status = kubernetes.MissingDatabaseStatus
		}
		statuses[name] = status
	}
	return statuses
}

func (d *DeployService) GetDatabaseLogs(ctx context.Context, database Database, lines chan string) error {
	return d.svc.GetPostgresLogs(ctx, kubernetes.Resource{
		Namespace: database.Namespace,
		Name:      database.Name,
	}, lines)
}

func (d *DeployService) DeleteDatabaseEnv(ctx context.Context, database Database) (map[string]string, error) {
	return d.svc.GetSecret(ctx, kubernetes.Resource{
		Namespace: database.Namespace,
		Name:      database.Name,
	})
}

func (d *DeployService) CreateDatabase(ctx context.Context, database Database) error {
	switch database.Engine {
	case "postgres":
		return d.svc.CreatePostgresDatabase(ctx, kubernetes.Resource{
			Namespace: database.Namespace,
			Name:      database.Name,
			Engine:    database.Engine,
			StorageGB: database.StorageGB,
		})
	default:
		return errors.New("unsupported database engine")
	}
}

func (d *DeployService) DatabaseUsage(ctx context.Context, database Database) (kubernetes.DatabaseUsage, error) {
	return d.svc.DatabaseUsage(ctx, kubernetes.Resource{
		Namespace: database.Namespace,
		Name:      database.Name,
	})
}

func (d *DeployService) DeleteDatabase(ctx context.Context, database Database) error {
	switch database.Engine {
	case "postgres":
		return d.svc.DeletePostgresDatabase(ctx, kubernetes.Resource{
			Namespace: database.Namespace,
			Name:      database.Name,
		})
	default:
		return errors.New("unsupported database engine")
	}
}

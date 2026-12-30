package deploy

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/timmyjinks/tysoncloud/kubernetes"
)

// statusTimeout keeps an unreachable cluster from hanging the database pages.
const statusTimeout = 5 * time.Second

const (
	EnginePostgres = "postgres"
	EngineRedis    = "redis"
	EngineMongoDB  = "mongodb"
)

var (
	errUnsupportedEngine = errors.New("unsupported database engine")
	errNoUsage           = errors.New("this database engine doesn't report its size")
)

func DatabasePort(engine string) (int32, bool) {
	switch engine {
	case EnginePostgres:
		return 5432, true
	case EngineRedis:
		return kubernetes.RedisPort, true
	case EngineMongoDB:
		return kubernetes.MongoDBPort, true
	}
	return 0, false
}

func databaseToResource(database Database) kubernetes.Resource {
	return kubernetes.Resource{
		Namespace: database.Namespace,
		Name:      database.Name,
		Engine:    database.Engine,
		StorageGB: database.StorageGB,
	}
}

var unknownDatabaseStatus = kubernetes.DatabaseStatus{
	Status: kubernetes.DatabaseUnknown,
	Reason: "Couldn't reach the cluster to check the database.",
}

// DatabaseStatus reads a database's status from the cluster. It doesn't fail:
// if the cluster can't be read the status is unknown.
func (d *DeployService) DatabaseStatus(ctx context.Context, database Database) kubernetes.DatabaseStatus {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()

	var status kubernetes.DatabaseStatus
	var err error
	switch database.Engine {
	case EnginePostgres:
		status, err = d.svc.GetPostgresStatus(ctx, databaseToResource(database))
	case EngineRedis, EngineMongoDB:
		status, err = d.svc.GetContainerDatabaseStatus(ctx, databaseToResource(database))
	default:
		err = errUnsupportedEngine
	}
	if err != nil {
		slog.Error("couldn't read database status", "namespace", database.Namespace, "name", database.Name, "err", err)
		return unknownDatabaseStatus
	}
	return status
}

func (d *DeployService) DatabaseStatuses(ctx context.Context, namespace string, databases []Database) map[string]kubernetes.DatabaseStatus {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()

	statuses := make(map[string]kubernetes.DatabaseStatus, len(databases))
	collect := func(list func(context.Context, string) (map[string]kubernetes.DatabaseStatus, error), engines ...string) {
		var names []string
		for _, database := range databases {
			if slices.Contains(engines, database.Engine) {
				names = append(names, database.Name)
			}
		}
		if len(names) == 0 {
			return
		}
		found, err := list(ctx, namespace)
		if err != nil {
			slog.Error("couldn't list database statuses", "namespace", namespace, "engines", engines, "err", err)
		}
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
	}
	collect(d.svc.ListPostgresStatuses, EnginePostgres)
	collect(d.svc.ListContainerDatabaseStatuses, EngineRedis, EngineMongoDB)
	return statuses
}

func (d *DeployService) GetDatabaseLogs(ctx context.Context, database Database, lines chan string) error {
	switch database.Engine {
	case EnginePostgres:
		return d.svc.GetPostgresLogs(ctx, databaseToResource(database), lines)
	case EngineRedis, EngineMongoDB:
		return d.svc.GetContainerDatabaseLogs(ctx, databaseToResource(database), lines)
	default:
		return errUnsupportedEngine
	}
}

func (d *DeployService) DeleteDatabaseEnv(ctx context.Context, database Database) (map[string]string, error) {
	return d.svc.GetSecret(ctx, kubernetes.Resource{
		Namespace: database.Namespace,
		Name:      database.Name,
	})
}

func (d *DeployService) CreateDatabase(ctx context.Context, database Database) error {
	switch database.Engine {
	case EnginePostgres:
		return d.svc.CreatePostgresDatabase(ctx, databaseToResource(database))
	case EngineRedis, EngineMongoDB:
		return d.svc.CreateContainerDatabase(ctx, databaseToResource(database))
	default:
		return errUnsupportedEngine
	}
}

func (d *DeployService) DatabaseUsage(ctx context.Context, database Database) (kubernetes.DatabaseUsage, error) {
	if database.Engine != EnginePostgres {
		return kubernetes.DatabaseUsage{}, errNoUsage
	}
	return d.svc.DatabaseUsage(ctx, databaseToResource(database))
}

func (d *DeployService) DeleteDatabase(ctx context.Context, database Database) error {
	switch database.Engine {
	case EnginePostgres:
		return d.svc.DeletePostgresDatabase(ctx, databaseToResource(database))
	case EngineRedis, EngineMongoDB:
		return d.svc.DeleteContainerDatabase(ctx, databaseToResource(database))
	default:
		return errUnsupportedEngine
	}
}

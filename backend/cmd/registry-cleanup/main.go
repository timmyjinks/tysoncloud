package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/timmyjinks/tysoncloud/db"
	"github.com/timmyjinks/tysoncloud/kubernetes"
	"github.com/timmyjinks/tysoncloud/registry"
	"github.com/timmyjinks/tysoncloud/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	remove, err := strconv.ParseBool(os.Getenv("REGISTRY_CLEANUP_DELETE"))
	if err != nil {
		log.Fatalf("REGISTRY_CLEANUP_DELETE must be true or false: %v", err)
	}
	pool, err := db.NewPool(os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("connect to the database: %v", err)
	}
	defer pool.Close()
	storeService := store.New(pool)
	kubernetesService, err := kubernetes.NewKubernetesService("", "")
	if err != nil {
		log.Fatalf("connect to the cluster: %v", err)
	}

	cleanup := registry.Cleanup{
		Storage: registry.Storage{Root: os.Getenv("REGISTRY_ROOT")},
		Delete:  remove,
		Images: func(ctx context.Context) ([]string, error) {
			stored, err := storeService.GetServiceImages()
			if err != nil {
				return nil, err
			}
			running, err := kubernetesService.ImagesInUse(ctx)
			if err != nil {
				return nil, err
			}
			return append(stored, running...), nil
		},
		Services: func(context.Context) ([]string, error) {
			return storeService.GetGithubServiceResourceNames()
		},
		Now: time.Now,
	}
	if err := cleanup.Run(ctx); err != nil {
		log.Fatal(err)
	}
}

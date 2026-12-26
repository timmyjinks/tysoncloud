package main

import (
	"context"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/timmyjinks/tysoncloud/config"
	"github.com/timmyjinks/tysoncloud/db"
	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/github"
	"github.com/timmyjinks/tysoncloud/kubernetes"
	"github.com/timmyjinks/tysoncloud/server"
	"github.com/timmyjinks/tysoncloud/store"
)

const networkPolicyInterval = 5 * time.Minute

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}

	pool, err := db.NewPool(cfg.Database.URL)
	if err != nil {
		panic(err)
	}
	defer pool.Close()
	storeService := store.New(pool)

	kubernetesService, err := kubernetes.NewKubernetesService(cfg.KubeConfig, cfg.Server.ClusterIp)
	if err != nil {
		panic(err)
	}

	if cfg.Registry.DockerConfigDir != "" {
		dockerCfg, err := os.ReadFile(filepath.Join(cfg.Registry.DockerConfigDir, "config.json"))
		if err != nil {
			log.Fatalf("read registry docker config: %v", err)
		}
		if err := kubernetesService.ConfigureRegistryPull(cfg.Registry.URL, dockerCfg); err != nil {
			log.Fatal(err)
		}
	}

	deployService := deploy.NewDeployService(kubernetesService)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := deployService.ReconcileProjects(ctx); err != nil {
			slog.Error("reconcile project namespaces failed", "err", err)
		}
		for range time.Tick(networkPolicyInterval) {
			ctx, cancel := context.WithTimeout(context.Background(), networkPolicyInterval)
			if err := deployService.ReconcileNetworkPolicies(ctx); err != nil {
				slog.Error("reconcile network policies failed", "err", err)
			}
			cancel()
		}
	}()

	githubService := github.NewService(cfg.Github, cfg.Registry).WithBuildkit(cfg.Buildkit)

	clerk.SetKey(cfg.Server.ClerkApiKey)

	taskRegistry := server.NewTaskRegistry()

	app := &server.Application{
		Config:       cfg,
		Store:        storeService,
		Deploy:       deployService,
		Github:       githubService,
		TaskRegistry: taskRegistry,
	}

	s := server.Mount(app)
	err = app.Start(s)
	log.Fatal(err)
}

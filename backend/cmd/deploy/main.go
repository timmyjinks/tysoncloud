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
	"github.com/timmyjinks/tysoncloud/scan"
	"github.com/timmyjinks/tysoncloud/server"
	"github.com/timmyjinks/tysoncloud/store"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}

	supabaseCli, err := db.NewSupabaseStorage(cfg.Supabase.ProjectURL, cfg.Supabase.APIKey)
	if err != nil {
		panic(err)
	}
	supabaseService := store.NewSupabaseStore(supabaseCli)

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
	}()

	githubService := github.NewService(cfg.Github, cfg.Registry).WithBuildkit(cfg.Buildkit)

	scanner := scan.NewScanner(cfg.Scan, cfg.Registry)
	if err := supabaseService.FailInterruptedImageScans(); err != nil {
		slog.Error("failed to clean up interrupted image scans", "err", err)
	}

	clerk.SetKey(cfg.Server.ClerkApiKey)

	taskRegistry := server.NewTaskRegistry()

	app := &server.Application{
		Config:       cfg,
		Supabase:     supabaseService,
		Deploy:       deployService,
		Github:       githubService,
		Scanner:      scanner,
		TaskRegistry: taskRegistry,
	}

	s := server.Mount(app)
	err = app.Start(s)
	log.Fatal(err)
}

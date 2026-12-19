package config

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

type Config struct {
	Server     Server
	Supabase   Supabase
	Github     Github
	Registry   Registry
	KubeConfig string `env:"KUBECONFIG"`
}

type Server struct {
	Addr                 string `env:"ADDR"`
	AllowedOrigins       string `env:"ALLOWED_ORIGINS"`
	ClerkApiKey          string `env:"CLERK_API_KEY"`
	ClusterIp            string `env:"CLUSTER_IP"`
	MaxProjects          int    `env:"MAX_PROJECTS"`
	TenantInstance       string `env:"TENANT_INSTANCE"`
	TenantServiceAccount string `env:"TENANT_SERVICE_ACCOUNT"`
}

type Github struct {
	WebhookSecret       string `env:"GITHUB_WEBHOOK_SECRET"`
	AppSlug             string `env:"GITHUB_APP_SLUG"`
	AppID               string `env:"GITHUB_APP_ID"`
	AppPrivateKey       string `env:"GITHUB_APP_PRIVATE_KEY"`
	InstallationToken   string `env:"GITHUB_INSTALLATION_TOKEN"`
	ClientID            string `env:"GITHUB_APP_CLIENT_ID"`
	ClientSecret        string `env:"GITHUB_APP_CLIENT_SECRET"`
	MaxConcurrentBuilds int    `env:"MAX_CONCURRENT_BUILDS"`
}

type Registry struct {
	URL string `env:"REGISTRY_URL"`
}

type Supabase struct {
	ProjectURL string `env:"SUPABASE_URL"`
	APIKey     string `env:"SUPABASE_API_KEY"`
}

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil {
		slog.Error(err.Error())
	}

	return Config{
		Server: Server{
			Addr:                 getString("ADDR", ":8080"),
			AllowedOrigins:       getString("ALLOWED_ORIGINS", ""),
			ClerkApiKey:          getStringOrDie("CLERK_API_KEY"),
			ClusterIp:            getString("CLUSTER_IP", "192.168.0.18"),
			MaxProjects:          getInt("MAX_PROJECTS", 10),
			TenantInstance:       getString("TENANT_INSTANCE", "prod"),
			TenantServiceAccount: getString("TENANT_SERVICE_ACCOUNT", ""),
		},
		Supabase: Supabase{
			ProjectURL: getStringOrDie("SUPABASE_URL"),
			APIKey:     getStringOrDie("SUPABASE_API_KEY"),
		},
		Github: Github{
			WebhookSecret:       getStringOrDie("GITHUB_WEBHOOK_SECRET"),
			AppSlug:             getString("GITHUB_APP_SLUG", ""),
			AppID:               getString("GITHUB_APP_ID", ""),
			AppPrivateKey:       getString("GITHUB_APP_PRIVATE_KEY", ""),
			InstallationToken:   getString("GITHUB_INSTALLATION_TOKEN", ""),
			ClientID:            getString("GITHUB_APP_CLIENT_ID", ""),
			ClientSecret:        getString("GITHUB_APP_CLIENT_SECRET", ""),
			MaxConcurrentBuilds: getInt("MAX_CONCURRENT_BUILDS", 2),
		},
		Registry: Registry{
			URL: getString("REGISTRY_URL", "10.43.41.193:5000"),
		},
		KubeConfig: getString("KUBECONFIG", "~/.kube/config"),
	}, nil
}

func getString(key, fallback string) string {
	val := os.Getenv(key)
	if val == "" {
		return fallback
	}
	return val
}

func getStringOrDie(key string) string {
	val := os.Getenv(key)
	if val == "" {
		panic(fmt.Errorf("env is required for key: %s", key))
	}
	return val
}

func getInt(key string, fallback int) int {
	val := os.Getenv(key)
	i, err := strconv.Atoi(val)
	if err != nil {
		return fallback
	}
	return i
}

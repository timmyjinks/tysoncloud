package server

import (
	"time"
)

type FeaturesResponse struct {
	PrivateServices bool `json:"private_services"`
	PreviousLogs    bool `json:"previous_logs"`
	Environments    bool `json:"environments"`
}

type VolumeResponse struct {
	Id        string    `json:"id"`
	ServiceId string    `json:"service_id"`
	MountPath string    `json:"mount_path"`
	StorageGB int32     `json:"storage_gb"`
	CreatedAt time.Time `json:"created_at"`
}

type VolumeCreateRequest struct {
	MountPath string `json:"mount_path"`
	StorageGB int32  `json:"storage_gb"`
}

type DatabaseResponse struct {
	Id             string            `json:"id"`
	ProjectId      string            `json:"project_id"`
	EnvironmentId  string            `json:"environment_id"`
	Name           string            `json:"name"`
	Engine         string            `json:"engine"`
	Port           int32             `json:"port"`
	Storage        int32             `json:"storage"`
	InternalDomain string            `json:"internal_domain"`
	Env            map[string]string `json:"env"`
	Status         string            `json:"status"`
	StatusReason   string            `json:"status_reason,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
}

type DatabaseCreateRequest struct {
	Name      string `json:"name"`
	Engine    string `json:"engine"`
	StorageGB int32  `json:"storage_gb"`
	// EnvironmentId is production when empty.
	EnvironmentId string `json:"environment_id"`
}

type DatabaseUpdateRequest struct {
	Name      *string `json:"name,omitempty"`
	Engine    *string `json:"engine,omitempty"`
	StorageGB *int32  `json:"storage_gb"`
}

type DatabaseDeleteRequest struct {
	Id string `json:"id"`
}

type BulkDeleteRequest struct {
	Ids []string `json:"ids"`
}

type FailedDelete struct {
	Id    string `json:"id"`
	Error string `json:"error"`
}

type BulkDeleteResponse struct {
	Deleted []string       `json:"deleted"`
	Failed  []FailedDelete `json:"failed"`
}

type ServiceResponse struct {
	Id             string            `json:"id"`
	ProjectId      string            `json:"project_id"`
	EnvironmentId  string            `json:"environment_id"`
	Name           string            `json:"name"`
	Image          string            `json:"image"`
	Port           int32             `json:"port"`
	Status         string            `json:"status"`
	PublicDomain   string            `json:"public_domain"`
	InternalDomain string            `json:"private_domain"`
	Public         bool              `json:"public"`
	Env            map[string]string `json:"env"`
	CreatedAt      time.Time         `json:"created_at"`
}

type ServiceCreateRequest struct {
	Name   string  `json:"name"`
	Image  string  `json:"image"`
	Port   int32   `json:"port"`
	Domain *string `json:"domain"`
	Env    string  `json:"env"`
	Public *bool   `json:"public,omitempty"`
	// EnvironmentId is production when empty.
	EnvironmentId string `json:"environment_id"`
}

type ServiceCreateResponse struct {
	TaskId string `json:"task_id"`
}

type ServiceUpdateRequest struct {
	Name   *string `json:"name,omitempty"`
	Image  *string `json:"image,omitempty"`
	Port   *int32  `json:"port,omitempty"`
	Domain *string `json:"domain"`
	Env    *string `json:"env"`
	Public *bool   `json:"public,omitempty"`
}

type ServiceDeleteRequest struct {
	Id string `json:"id"`
}

type GithubServiceResponse struct {
	Id            string `json:"id"`
	ProjectId     string `json:"project_id"`
	EnvironmentId string `json:"environment_id"`
	Name          string `json:"name"`
	Repo          string `json:"repo_name"`
	RepoId        int64  `json:"repo_id"`
	RootDir       string `json:"root_dir"`
	Branch        string `json:"branch"`
	// CommitSHA is empty until the first deploy that recorded it.
	CommitSHA      string            `json:"commit_sha"`
	Port           int32             `json:"port"`
	Status         string            `json:"status"`
	PublicDomain   string            `json:"public_domain"`
	InternalDomain string            `json:"private_domain"`
	Public         bool              `json:"public"`
	Env            map[string]string `json:"env"`
	CreatedAt      time.Time         `json:"created_at"`
}

type GithubServiceCreateRequest struct {
	Name    string  `json:"name"`
	Repo    string  `json:"repo"`
	RepoId  int64   `json:"repo_id"`
	Port    int32   `json:"port"`
	Domain  *string `json:"domain"`
	RootDir string  `json:"root_dir"`
	Branch  string  `json:"branch"`
	Env     string  `json:"env"`
	Public  *bool   `json:"public,omitempty"`
	// EnvironmentId is production when empty.
	EnvironmentId string `json:"environment_id"`
}

type GithubServiceUpdateRequest struct {
	Name   *string `json:"name"`
	Port   *int32  `json:"port"`
	Domain *string `json:"domain"`
	Env    *string `json:"env"`
	Branch *string `json:"branch"`
	Public *bool   `json:"public,omitempty"`
}

type GithubServiceDeleteRequest struct {
	Id string `json:"id"`
}

type PreviewEnvironmentServiceResponse struct {
	Id              string            `json:"id"`
	PreviewEnvId    string            `json:"preview_env_id"`
	EnvName         string            `json:"env_name"`
	SourceType      string            `json:"source_type"`
	SourceServiceId string            `json:"source_service_id"`
	GithubServiceId string            `json:"github_service_id"`
	ServiceName     string            `json:"service_name"`
	RepoName        string            `json:"repo_name"`
	Engine          string            `json:"engine,omitempty"`
	Pr              int               `json:"pr"`
	PrURL           string            `json:"pr_url"`
	Branch          string            `json:"branch"`
	Public          bool              `json:"public"`
	Hostname        string            `json:"hostname"`
	URL             string            `json:"url"`
	Env             map[string]string `json:"env"`
	PreviewURL      string            `json:"preview_url"`
	Port            int32             `json:"port"`
	Status          string            `json:"status,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
}

type PreviewEnvironmentResponse struct {
	Id        string    `json:"id"`
	ProjectId string    `json:"project_id"`
	Name      string    `json:"name"`
	Pr        int       `json:"pr"`
	Namespace string    `json:"namespace"`
	CreatedAt time.Time `json:"created_at"`
}

type PreviewEnvironmentServicesResponse struct {
	Id        string                              `json:"id"`
	ProjectId string                              `json:"project_id"`
	Name      string                              `json:"name"`
	Pr        int                                 `json:"pr"`
	Namespace string                              `json:"namespace"`
	Services  []PreviewEnvironmentServiceResponse `json:"services"`
	CreatedAt time.Time                           `json:"created_at"`
}

type PreviewEnvironmentServiceUpdateRequest struct {
	Env  *string `json:"env,omitempty"`
	Port *int32  `json:"port,omitempty"`
}

type ProjectResponse struct {
	Id   string `json:"id"`
	Name string `json:"name"`
	// PreviewBaseEnvironmentId is empty when previews copy production.
	PreviewBaseEnvironmentId string `json:"preview_base_environment_id"`
}

type ProjectIncludeResponse struct {
	ProjectResponse
	Environments []EnvironmentResponse `json:"environments,omitzero"`
	Services     []any                 `json:"services,omitzero"`
}

type DockerServiceItem struct {
	Kind            string `json:"kind"`
	ProjectName     string `json:"project_name"`
	EnvironmentName string `json:"environment_name"`
	ServiceResponse
}

type GithubServiceItem struct {
	Kind            string `json:"kind"`
	ProjectName     string `json:"project_name"`
	EnvironmentName string `json:"environment_name"`
	GithubServiceResponse
}

type DatabaseItem struct {
	Kind            string `json:"kind"`
	ProjectName     string `json:"project_name"`
	EnvironmentName string `json:"environment_name"`
	DatabaseResponse
}

type OverviewResponse struct {
	Projects       []ProjectResponse       `json:"projects"`
	Environments   []EnvironmentResponse   `json:"environments"`
	Services       []ServiceResponse       `json:"services"`
	GithubServices []GithubServiceResponse `json:"github_services"`
	Databases      []DatabaseResponse      `json:"databases"`
}

type ProjectCreateRequest struct {
	Name string `json:"name"`
}

type ProjectUpdateRequest struct {
	Name *string `json:"name,omitempty"`
	// PreviewBaseEnvironmentId is the environment that previews copy.
	PreviewBaseEnvironmentId *string `json:"preview_base_environment_id,omitempty"`
}

type GithubConnectionResponse struct {
	Id             string    `json:"id"`
	UserId         string    `json:"user_id"`
	InstallationId int64     `json:"installation_id"`
	CreatedAt      time.Time `json:"created_at"`
}

type GithubConnectionCreateRequest struct {
	InstallationId int64  `json:"installation_id"`
	Code           string `json:"code"`
}

type ProjectConfigRequest struct {
	Content string `json:"content"`
	// EnvironmentId is production when empty.
	EnvironmentId string `json:"environment_id"`
}

// Services is a [[services]] table of a config file. The CLI reads the same
// format (internal/config in tysoncloud-cli), so the two must stay in step.
type Services struct {
	Name   string            `toml:"name"`
	Image  string            `toml:"image"`
	Port   int               `toml:"port"`
	Public *bool             `toml:"public"`
	Domain *string           `toml:"domain"`
	Env    map[string]string `toml:"env"`
	Volume *Volume
}

type Databases struct {
	Name      string `toml:"name"`
	Engine    string `toml:"engine"`
	StorageGB int    `toml:"storage_gb"`
}

type Volume struct {
	MountPath string `toml:"mount_path"`
	StorageGB int    `toml:"storage_gb"`
}

type Config struct {
	Services  []Services  `toml:"services"`
	Databases []Databases `toml:"databases"`
}

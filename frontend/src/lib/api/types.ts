export type Project = {
  id: string;
  name: string;
  preview_base_environment_id?: string; // empty when previews copy production
};

export type ProjectResources = Project & {
  environments: Environment[];
  services: (
    | (Service & { kind: "docker" })
    | (GithubService & { kind: "github" })
    | (Database & { kind: "database" })
  )[];
};

export type ProjectCreateRequest = {
  name: string;
};

export type ProjectUpdateRequest = {
  name?: string;
  preview_base_environment_id?: string;
};

export type Environment = {
  id: string;
  project_id: string;
  name: string;
  namespace: string;
  pr?: number; // only previews have one
  resources: number;
  created_at: string;
};

export type EnvironmentCreateRequest = {
  name: string;
  copy_from?: string;
  /** The branch to deploy, by the id of the GitHub service that is copied. */
  branches?: Record<string, string>;
};

export type PromotionItem = {
  key: string;
  type: "service" | "github_service" | "database";
  name: string;
  action: "create" | "update" | "unchanged" | "blocked" | "only_in_production";
  reason?: string;
  changes: { field: string; from: string; to: string }[];
  missing_env: string[];
  requires: string[];
  status?: string;
};

export type Promotion = {
  environment_id: string;
  fingerprint: string;
  items: PromotionItem[];
};

export type PromotionRequest = {
  fingerprint: string;
  items: string[];
};

export type Service = {
  id: string;
  project_id: string;
  environment_id: string;
  name: string;
  image: string;
  port: number;
  status: string;
  public_domain: string;
  public?: boolean; // missing from older APIs, where every service is public
  private_domain: string; // conceptually "internal_domain"
  env: Record<string, string>;
  created_at: string;
};

export type ServiceCreateRequest = {
  environment_id?: string; // production when missing
  name: string;
  image: string;
  port: number;
  domain?: string | null;
  public?: boolean;
  env?: string;
};

export type ServiceUpdateRequest = {
  name?: string;
  image?: string;
  port?: number;
  domain?: string | null;
  public?: boolean;
  env?: string;
};

export type Database = {
  id: string;
  project_id: string;
  environment_id: string;
  name: string;
  engine: string;
  port: number;
  storage: number;
  internal_domain: string;
  env: Record<string, string>;
  status?: string; // missing from older APIs
  status_reason?: string;
  created_at: string;
};

export type DatabaseUsage = {
  available: boolean;
  data_bytes?: number;
  wal_bytes?: number;
};

export type DatabaseCreateRequest = {
  environment_id?: string; // production when missing
  name: string;
  engine: string;
  storage_gb: number;
};

export type DatabaseUpdateRequest = {
  name?: string;
  engine?: string;
  storage_gb?: number;
};

export type Volume = {
  id: string;
  service_id: string;
  mount_path: string;
  storage_gb: number;
  created_at: string;
};

export type VolumeCreateRequest = {
  mount_path: string;
  storage_gb: number;
};

export type ApiError = {
  error?: string;
  message?: string;
  issues?: { line?: number; message: string }[];
};

export type BulkDeleteResponse = {
  deleted: string[];
  failed: { id: string; error: string }[];
};

export type ProjectConfigApplyRequest = {
  environment_id?: string; // production when missing
  content: string;
};

export type GithubService = {
  id: string;
  project_id: string;
  environment_id: string;
  name: string;
  repo_name: string;
  repo_id: number;
  root_dir: string;
  branch: string;
  commit_sha: string; // empty until the first deploy that recorded it
  port: number;
  status: string;
  public_domain: string;
  public?: boolean; // missing from older APIs, where every service is public
  private_domain: string;
  env: Record<string, string>;
  created_at: string;
};

export type GithubServiceCreateRequest = {
  environment_id?: string; // production when missing
  name: string;
  repo: string;
  repo_id: number;
  port: number;
  domain?: string | null;
  public?: boolean;
  root_dir: string;
  branch?: string;
  env?: string;
};

export type GithubServiceUpdateRequest = {
  name?: string;
  port?: number;
  domain?: string | null;
  public?: boolean;
  env?: string;
  branch?: string;
};

export type GithubConnection = {
  id: string;
  user_id: string;
  installation_id: number;
  created_at: string;
};

export type GithubConnectionCreateRequest = {
  installation_id: number;
  // GitHub user-authorization code from the install redirect; the backend
  // exchanges it to prove the user can access the installation.
  code: string;
};

export type GithubRepo = {
  id: number;
  name: string;
  full_name: string;
  clone_url: string;
  html_url: string;
  private: boolean;
  default_branch: string;
};

export type GithubReposResponse = {
  total_count: number;
  repositories: GithubRepo[];
};

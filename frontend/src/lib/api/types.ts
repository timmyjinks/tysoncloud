export type Project = {
  id: string;
  name: string;
};

export type ProjectCreateRequest = {
  name: string;
};

export type ProjectUpdateRequest = {
  name?: string;
};

export type Service = {
  id: string;
  project_id: string;
  name: string;
  image: string;
  port: number;
  status: string;
  public_domain: string;
  private_domain: string; // conceptually "internal_domain"
  env: Record<string, string>;
  created_at: string;
};

export type ServiceCreateRequest = {
  name: string;
  image: string;
  port: number;
  domain?: string | null;
  env?: string;
};

export type ServiceUpdateRequest = {
  name?: string;
  image?: string;
  port?: number;
  domain?: string | null;
  env?: string;
};

export type Database = {
  id: string;
  project_id: string;
  name: string;
  engine: string;
  port: number;
  storage: number;
  internal_domain: string;
  env: Record<string, string>;
  created_at: string;
};

export type DatabaseCreateRequest = {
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

export type Severity = "CRITICAL" | "HIGH" | "MEDIUM" | "LOW" | "UNKNOWN";

export type Vulnerability = {
  id: string;
  package: string;
  installed_version: string;
  fixed_version?: string;
  severity: Severity;
  title?: string;
  url?: string;
  target?: string;
};

export type ImageScanStatus = "pending" | "scanning" | "completed" | "failed";

export type ImageScan = {
  id: string;
  service_id: string;
  image: string;
  status: ImageScanStatus;
  error?: string;
  package_count: number;
  summary: { critical: number; high: number; medium: number; low: number; unknown: number };
  vulnerabilities: Vulnerability[];
  created_at: string;
  started_at?: string;
  completed_at?: string;
};

export type ProjectConfigApplyRequest = {
  content: string;
};

export type GithubService = {
  id: string;
  project_id: string;
  name: string;
  repo_name: string;
  repo_id: number;
  root_dir: string;
  branch: string;
  port: number;
  status: string;
  public_domain: string;
  private_domain: string;
  env: Record<string, string>;
  created_at: string;
};

export type GithubServiceCreateRequest = {
  name: string;
  repo: string;
  repo_id: number;
  port: number;
  domain?: string | null;
  root_dir: string;
  branch?: string;
  env?: string;
};

export type GithubServiceUpdateRequest = {
  name?: string;
  port?: number;
  domain?: string | null;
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

export type PreviewEnvironmentService = {
  id: string;
  preview_env_id: string;
  env_name: string;
  source_type: string;
  source_service_id: string;
  github_service_id: string;
  service_name: string;
  repo_name: string;
  engine: string;
  pr: number;
  pr_url: string;
  branch: string;
  hostname: string;
  url: string;
  env: Record<string, string>;
  preview_url: string;
  port: number;
  status: string;
  created_at: string;
};

export type PreviewEnvironment = {
  id: string;
  project_id: string;
  name: string;
  pr: number;
  namespace: string;
  created_at: string;
};

export type PreviewEnvironmentServiceUpdateRequest = {
  env?: string;
  port?: number;
};

export type PreviewEnvironmentServices = {
  id: string;
  project_id: string;
  name: string;
  pr: number;
  namespace: string;
  services: PreviewEnvironmentService[];
  created_at: string;
};

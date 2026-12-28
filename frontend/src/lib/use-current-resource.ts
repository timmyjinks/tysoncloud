import { useParams, useSearch } from "@tanstack/react-router";
import { useDatabase } from "@/lib/api/databases";
import { useGithubService } from "@/lib/api/github";
import { useProjectPreviewEnvironment } from "@/lib/api/previews";
import { useService } from "@/lib/api/services";

const DETAIL_PATHS = {
  service: "services",
  github_service: "github_services",
  database: "databases",
} as const;

export function useCurrentResource() {
  const params = useParams({ strict: false });
  const search = useSearch({ strict: false });
  const projectId = params.projectId ?? "";
  const env = typeof search.env === "string" ? search.env : undefined;
  const id = params.serviceId ?? params.githubServiceId ?? params.databaseId;
  const kind = params.serviceId
    ? "service"
    : params.githubServiceId
      ? "github_service"
      : "database";

  const service = useService(params.serviceId ?? "", { enabled: !env });
  const githubService = useGithubService(params.githubServiceId ?? "", { enabled: !env });
  const database = useDatabase(params.databaseId ?? "", { enabled: !env });
  const preview = useProjectPreviewEnvironment(projectId, id && env ? env : null);

  const production = { service, github_service: githubService, database }[kind];
  const query = env ? preview : production;
  const name = env
    ? preview.data?.services.find((s) => s.source_service_id === id)?.service_name
    : production.data?.name;

  return {
    projectId,
    id: id ?? "",
    env,
    name,
    path: id ? `/projects/${projectId}/${DETAIL_PATHS[kind]}/${id}` : undefined,
    logsPath: env
      ? `/projects/${projectId}/preview_environments/${env}/services/${id}/logs`
      : `/projects/${projectId}/${DETAIL_PATHS[kind]}/${id}/logs`,
    isDatabase: kind === "database",
    error: query.error,
    isLoading: query.isLoading,
    refetch: query.refetch,
  };
}

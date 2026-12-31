import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearch } from "@tanstack/react-router";
import { api } from "./client";
import { projectKeys } from "./projects";
import type {
  Environment,
  EnvironmentCreateRequest,
  Promotion,
  PromotionRequest,
} from "./types";

export const environmentKeys = {
  byProject: (projectId: string) => ["projects", projectId, "environments"] as const,
  promotion: (projectId: string, environmentId: string) =>
    ["projects", projectId, "environments", environmentId, "promotion"] as const,
};

export function isProduction(environment: Environment): boolean {
  return environment.name === "production";
}

export function isPreview(environment: Environment | undefined): boolean {
  return environment?.pr != null;
}

/** The `?env=` that opens an environment. Production is the default, so it has none. */
export function environmentSearch(environment: Environment): { env?: string } {
  return { env: isProduction(environment) ? undefined : environment.id };
}

export function useEnvironments(projectId: string) {
  return useQuery({
    queryKey: environmentKeys.byProject(projectId),
    queryFn: () => api.get<Environment[]>(`/projects/${projectId}/environments`),
    enabled: !!projectId,
  });
}

/** The environment in the URL. */
export function useCurrentEnvironment(projectId: string) {
  const { env } = useSearch({ from: "/projects/$projectId" });
  const query = useEnvironments(projectId);
  const environment = query.data?.find((e) => (env ? e.id === env : isProduction(e)));
  return { ...query, env, environment };
}

/**
 * The environment that a resource is in, and the search params that lead back to
 * it. A link to a resource can be missing its `?env=`, so this doesn't rely on it.
 */
export function useResourceEnvironment(projectId: string, environmentId: string | undefined) {
  const { env } = useSearch({ from: "/projects/$projectId" });
  const { data, isLoading } = useEnvironments(projectId);
  const environment = data?.find((e) => e.id === environmentId);
  return { environment, isLoading, search: environment ? environmentSearch(environment) : { env } };
}

export function useCreateEnvironment(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: EnvironmentCreateRequest) =>
      api.post<Environment>(`/projects/${projectId}/environments`, body),
    onSuccess: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: environmentKeys.byProject(projectId) }),
        qc.invalidateQueries({ queryKey: projectKeys.resources(projectId) }),
      ]),
  });
}

export function useRenameEnvironment(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, name }: { id: string; name: string }) =>
      api.put<Environment>(`/projects/${projectId}/environments/${id}`, { name }),
    onSuccess: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: environmentKeys.byProject(projectId) }),
        qc.invalidateQueries({ queryKey: projectKeys.resources(projectId) }),
      ]),
  });
}

export function useDeleteEnvironment(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.delete<void>(`/projects/${projectId}/environments/${id}`),
    // The project too: previews go back to production if they copied this one.
    onSuccess: () => qc.invalidateQueries({ queryKey: projectKeys.detail(projectId) }),
  });
}

export function usePromotion(projectId: string, environmentId: string) {
  return useQuery({
    queryKey: environmentKeys.promotion(projectId, environmentId),
    queryFn: () =>
      api.get<Promotion>(`/projects/${projectId}/environments/${environmentId}/promotion`),
    // What is on screen is what gets promoted, so it only changes when asked to.
    staleTime: Infinity,
    gcTime: 0,
  });
}

export function usePromote(projectId: string, environmentId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: PromotionRequest) =>
      api.post<{ items: string[] }>(
        `/projects/${projectId}/environments/${environmentId}/promotion`,
        body,
      ),
    onSuccess: () =>
      Promise.all(
        [
          projectKeys.resources(projectId),
          ["projects", projectId, "github_services"],
          ["services"],
          ["github_services"],
          ["databases"],
        ].map((queryKey) => qc.invalidateQueries({ queryKey })),
      ),
  });
}

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import { refetchWhileUnsettled } from "./status";
import type {
  Project,
  ProjectCreateRequest,
  ProjectResources,
  ProjectUpdateRequest,
} from "./types";

export const projectKeys = {
  all: ["projects"] as const,
  detail: (id: string) => ["projects", id] as const,
  resources: (id: string) => ["projects", id, "resources"] as const,
  resourcesByEnvironment: (id: string, env?: string) =>
    ["projects", id, "resources", env ?? "production"] as const,
};

export function useProjects() {
  return useQuery({
    queryKey: projectKeys.all,
    queryFn: () => api.get<Project[]>("/projects"),
  });
}

export function useProject(id: string) {
  return useQuery({
    queryKey: projectKeys.detail(id),
    queryFn: () => api.get<Project>(`/projects/${id}`),
    enabled: !!id,
  });
}

export function useProjectResources(id: string, env?: string) {
  return useQuery({
    queryKey: projectKeys.resourcesByEnvironment(id, env),
    queryFn: () =>
      api.get<ProjectResources>(
        `/projects/${id}?include=environments,services&environment=${encodeURIComponent(env ?? "production")}`,
      ),
    enabled: !!id,
    placeholderData: (previous) => (previous?.id === id ? previous : undefined),
    refetchInterval: (query) => refetchWhileUnsettled(query, query.state.data?.services),
  });
}

export function useCreateProject() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ProjectCreateRequest) => api.post<void>("/projects", body),
    onSuccess: () => qc.invalidateQueries({ queryKey: projectKeys.all }),
  });
}

export function useUpdateProject(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ProjectUpdateRequest) => api.put<void>(`/projects/${id}`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: projectKeys.all });
      qc.invalidateQueries({ queryKey: projectKeys.detail(id) });
    },
  });
}

export function useDeleteProject() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.delete<void>(`/projects/${id}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: projectKeys.all }),
  });
}

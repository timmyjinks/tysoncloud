import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { loadServiceList } from "./project-include";
import { api, environmentQuery } from "./client";
import { refetchWhileUnsettled } from "./status";
import type {
  BulkDeleteResponse,
  Database,
  DatabaseCreateRequest,
  DatabaseUpdateRequest,
  DatabaseUsage,
} from "./types";

export const databaseKeys = {
  byProject: (projectId: string) => ["projects", projectId, "databases"] as const,
  byEnvironment: (projectId: string, env?: string) =>
    ["projects", projectId, "databases", env ?? "production"] as const,
  detail: (id: string) => ["databases", id] as const,
};

export function useDatabases(projectId: string, env?: string) {
  return useQuery({
    queryKey: databaseKeys.byEnvironment(projectId, env),
    queryFn: () =>
      loadServiceList(projectId, env, "database", () =>
        api.get<Database[]>(`/projects/${projectId}/databases${environmentQuery(env)}`),
      ),
    enabled: !!projectId,
    refetchInterval: refetchWhileUnsettled,
  });
}

export function useDatabase(id: string) {
  return useQuery({
    queryKey: databaseKeys.detail(id),
    queryFn: () => api.get<Database>(`/databases/${id}`),
    enabled: !!id,
    refetchInterval: refetchWhileUnsettled,
  });
}

export function useDatabaseUsage(id: string) {
  return useQuery({
    queryKey: [...databaseKeys.detail(id), "usage"],
    queryFn: () => api.get<DatabaseUsage>(`/databases/${id}/usage`),
    enabled: !!id,
    retry: false,
  });
}

export function useCreateDatabase(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: DatabaseCreateRequest) =>
      api.post<void>(`/projects/${projectId}/databases`, body),
    onSuccess: () => qc.invalidateQueries({ queryKey: databaseKeys.byProject(projectId) }),
  });
}

export function useUpdateDatabase(projectId: string, databaseId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: DatabaseUpdateRequest) =>
      api.put<void>(`/projects/${projectId}/databases/${databaseId}`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: databaseKeys.byProject(projectId) });
      qc.invalidateQueries({ queryKey: databaseKeys.detail(databaseId) });
    },
  });
}

export function useDeleteDatabase(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (databaseId: string) =>
      api.delete<void>(`/projects/${projectId}/databases/${databaseId}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: databaseKeys.byProject(projectId) }),
  });
}

export function useDeleteDatabases(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (databaseIds: string[]) =>
      api.delete<BulkDeleteResponse>(`/projects/${projectId}/databases`, { ids: databaseIds }),
    onSuccess: () => qc.invalidateQueries({ queryKey: databaseKeys.byProject(projectId) }),
  });
}

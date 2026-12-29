import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, environmentQuery } from "./client";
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

// A database's status is read live, so poll until it's ready. "failed" doesn't
// change by itself.
function pollWhileNotReady(data: Database | Database[] | undefined): number | false {
  const databases = Array.isArray(data) ? data : data ? [data] : [];
  return databases.some((d) => d.status === "pending" || d.status === "unknown") ? 5000 : false;
}

export function useDatabases(projectId: string, env?: string) {
  return useQuery({
    queryKey: databaseKeys.byEnvironment(projectId, env),
    queryFn: () => api.get<Database[]>(`/projects/${projectId}/databases${environmentQuery(env)}`),
    enabled: !!projectId,
    refetchInterval: (query) => pollWhileNotReady(query.state.data),
  });
}

export function useDatabase(id: string) {
  return useQuery({
    queryKey: databaseKeys.detail(id),
    queryFn: () => api.get<Database>(`/databases/${id}`),
    enabled: !!id,
    refetchInterval: (query) => pollWhileNotReady(query.state.data),
  });
}

export function useDatabaseUsage(id: string, { enabled }: { enabled: boolean }) {
  return useQuery({
    queryKey: [...databaseKeys.detail(id), "usage"],
    queryFn: () => api.get<DatabaseUsage>(`/databases/${id}/usage`),
    enabled: !!id && enabled,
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

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import { projectKeys } from "./projects";
import { refetchWhileUnsettled } from "./status";
import type {
  BulkDeleteResponse,
  Database,
  DatabaseCreateRequest,
  DatabaseUpdateRequest,
  DatabaseUsage,
} from "./types";

export const databaseKeys = {
  detail: (id: string) => ["databases", id] as const,
};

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
    onSuccess: () => qc.invalidateQueries({ queryKey: projectKeys.resources(projectId) }),
  });
}

export function useUpdateDatabase(projectId: string, databaseId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: DatabaseUpdateRequest) =>
      api.put<void>(`/projects/${projectId}/databases/${databaseId}`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: projectKeys.resources(projectId) });
      qc.invalidateQueries({ queryKey: databaseKeys.detail(databaseId) });
    },
  });
}

export function useDeleteDatabase(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (databaseId: string) =>
      api.delete<void>(`/projects/${projectId}/databases/${databaseId}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: projectKeys.resources(projectId) }),
  });
}

export function useDeleteDatabases(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (databaseIds: string[]) =>
      api.delete<BulkDeleteResponse>(`/projects/${projectId}/databases`, { ids: databaseIds }),
    onSuccess: () => qc.invalidateQueries({ queryKey: projectKeys.resources(projectId) }),
  });
}

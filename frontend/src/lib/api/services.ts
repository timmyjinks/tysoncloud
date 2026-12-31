import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import { projectKeys } from "./projects";
import { refetchWhileUnsettled } from "./status";
import type { BulkDeleteResponse, Service, ServiceCreateRequest, ServiceUpdateRequest } from "./types";

export const serviceKeys = {
  detail: (id: string) => ["services", id] as const,
};

export function useService(id: string) {
  return useQuery({
    queryKey: serviceKeys.detail(id),
    queryFn: () => api.get<Service>(`/docker_services/${id}`),
    enabled: !!id,
    refetchInterval: refetchWhileUnsettled,
  });
}

export function useCreateService(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ServiceCreateRequest) =>
      api.post<void>(`/projects/${projectId}/docker_services`, body),
    onSuccess: () => qc.invalidateQueries({ queryKey: projectKeys.resources(projectId) }),
  });
}

export function useUpdateService(projectId: string, serviceId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ServiceUpdateRequest) =>
      api.put<void>(`/projects/${projectId}/docker_services/${serviceId}`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: projectKeys.resources(projectId) });
      qc.invalidateQueries({ queryKey: serviceKeys.detail(serviceId) });
    },
  });
}

export function useDeleteService(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (serviceId: string) =>
      api.delete<void>(`/projects/${projectId}/docker_services/${serviceId}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: projectKeys.resources(projectId) }),
  });
}

export function useDeleteServices(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (serviceIds: string[]) =>
      api.delete<BulkDeleteResponse>(`/projects/${projectId}/docker_services`, { ids: serviceIds }),
    onSuccess: () => qc.invalidateQueries({ queryKey: projectKeys.resources(projectId) }),
  });
}

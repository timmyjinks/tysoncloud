import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, ApiRequestError } from "./client";
import type { ImageScan } from "./types";

/** Which service table the scan belongs to; matches the API path segment. */
export type ScanServiceKind = "services" | "github_services";

export const scanKeys = {
  byService: (kind: ScanServiceKind, serviceId: string) => [kind, serviceId, "scan"] as const,
};

function scanPath(projectId: string, kind: ScanServiceKind, serviceId: string) {
  return `/projects/${projectId}/${kind}/${serviceId}`;
}

export function isScanInProgress(scan: ImageScan | null | undefined) {
  return scan?.status === "pending" || scan?.status === "scanning";
}

export function useImageScan(projectId: string, kind: ScanServiceKind, serviceId: string) {
  return useQuery({
    queryKey: scanKeys.byService(kind, serviceId),
    queryFn: async () => {
      try {
        return await api.get<ImageScan>(`${scanPath(projectId, kind, serviceId)}/scan`);
      } catch (err) {
        // Never scanned yet — treat 404 as "none", not an error state.
        if (err instanceof ApiRequestError && err.status === 404) return null;
        throw err;
      }
    },
    enabled: !!projectId && !!serviceId,
    // Scans run in the background after a deploy; poll until one settles.
    refetchInterval: (query) => (isScanInProgress(query.state.data) ? 4000 : false),
  });
}

export function useRescanImage(projectId: string, kind: ScanServiceKind, serviceId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api.post<ImageScan>(`${scanPath(projectId, kind, serviceId)}/scan`),
    onSuccess: (scan) => qc.setQueryData(scanKeys.byService(kind, serviceId), scan),
  });
}

export function useDownloadSbom(projectId: string, kind: ScanServiceKind, serviceId: string) {
  return useMutation({
    mutationFn: async (filename: string) => {
      const blob = await api.blob(`${scanPath(projectId, kind, serviceId)}/sbom`);
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    },
  });
}

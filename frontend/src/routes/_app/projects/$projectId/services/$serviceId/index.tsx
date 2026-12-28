import { useState } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useDeleteService, useService } from "@/lib/api/services";
import { useAttachVolume, useDetachVolume, useVolume } from "@/lib/api/volumes";
import {
  useDeletePreviewService,
  useProjectPreviewEnvironment,
} from "@/lib/api/previews";
import { getErrorMessage } from "@/lib/api/client";
import { ResourceMetaCard } from "@/components/resource-meta-card";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { DeleteConfirmDialog } from "@/components/delete-confirm-dialog";
import { ServiceLogsDrawer } from "@/components/service-logs-drawer";
import { ErrorBanner } from "@/components/error-banner";
import { PreviewServiceEditDialog } from "@/components/preview-service-edit-dialog";
import { SERVICE_RESOURCE_SUMMARY } from "@/lib/resource-limits";
import { DetailActions, DetailPage, DetailSection, PreviewNotice } from "@/components/detail-page";
import { EnvVars } from "@/components/env-vars";
import { LoadState } from "@/components/page-body";
import { pageHead } from "@/lib/site";

export const Route = createFileRoute("/_app/projects/$projectId/services/$serviceId/")({
  validateSearch: (search: Record<string, unknown>) => ({
    env: typeof search.env === "string" ? search.env : undefined,
  }),
  head: pageHead("Service"),
  component: ServiceDetail,
});

function ServiceDetail() {
  const { projectId, serviceId } = Route.useParams();
  const { env: previewEnvId } = Route.useSearch();
  const navigate = useNavigate();
  const previewDetail = useProjectPreviewEnvironment(projectId, previewEnvId ?? null);
  const previewEntry = previewDetail.data?.services.find(
    (s) => s.source_service_id === serviceId,
  );

  const {
    data: service,
    isLoading,
    error,
    refetch,
  } = useService(serviceId, { enabled: !previewEnvId });
  const {
    data: volume,
    error: volumeError,
    refetch: refetchVolume,
  } = useVolume(serviceId);
  const attachVolume = useAttachVolume(projectId, serviceId);
  const detachVolume = useDetachVolume(projectId, serviceId);
  const deleteService = useDeleteService(projectId);
  const deletePreview = useDeletePreviewService(projectId, previewEnvId ?? "");

  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const [mountPath, setMountPath] = useState("");
  const [storageGB, setStorageGB] = useState("5");
  const [logsOpen, setLogsOpen] = useState(false);
  const [editingPreview, setEditingPreview] = useState(false);

  if (previewEnvId) {
    if (previewDetail.isLoading || previewDetail.error || !previewEntry) {
      return (
        <LoadState
          label="Loading preview…"
          error={
            previewDetail.isLoading
              ? undefined
              : previewDetail.error
                ? getErrorMessage(previewDetail.error)
                : "We couldn't find that service in this preview environment."
          }
          onRetry={() => previewDetail.refetch()}
        />
      );
    }

    return (
      <DetailPage
        title={previewEntry.service_name}
        notice={
          <PreviewNotice entry={previewEntry} namespace={previewDetail.data?.namespace}>
            Changes apply here only and reset on the next sync.
          </PreviewNotice>
        }
        actions={
          <DetailActions
            label="Service actions"
            onLogs={() => setLogsOpen(true)}
            onUpdate={() => setEditingPreview(true)}
            onDelete={() => setConfirmingDelete(true)}
          />
        }
      >
        <ResourceMetaCard
          meta={[
            { label: "Status", value: previewEntry.status, status: true },
            {
              label: "Public domain",
              value: previewEntry.public === false ? "Off (private)" : previewEntry.hostname,
              mono: previewEntry.public !== false,
              href: previewEntry.url || undefined,
            },
            { label: "Port", value: String(previewEntry.port) },
            { label: "Limits", value: SERVICE_RESOURCE_SUMMARY },
            { label: "Service ID", value: previewEntry.source_service_id, mono: true },
          ]}
        />

        <EnvVars env={previewEntry.env} />

        <DeleteConfirmDialog
          open={confirmingDelete}
          onOpenChange={setConfirmingDelete}
          resourceName={previewEntry.service_name}
          resourceLabel="preview service"
          pending={deletePreview.isPending}
          error={deletePreview.error ? getErrorMessage(deletePreview.error) : undefined}
          onConfirm={() =>
            deletePreview.mutate(previewEntry.source_service_id, {
              onSuccess: () => navigate({ to: "/projects/$projectId", params: { projectId } }),
            })
          }
        />

        <ServiceLogsDrawer
          open={logsOpen}
          onOpenChange={setLogsOpen}
          projectId={projectId}
          serviceId={previewEntry.source_service_id}
          serviceName={previewEntry.service_name}
          preview={{ envId: previewEnvId, sourceId: previewEntry.source_service_id }}
        />

        <PreviewServiceEditDialog
          projectId={projectId}
          envId={previewEnvId}
          service={
            editingPreview
              ? {
                  sourceId: previewEntry.source_service_id,
                  serviceName: previewEntry.service_name,
                  env: previewEntry.env ?? {},
                  port: previewEntry.port,
                }
              : null
          }
          onClose={() => setEditingPreview(false)}
          onSaved={() => previewDetail.refetch()}
        />
      </DetailPage>
    );
  }

  if (error || isLoading || !service) {
    return (
      <LoadState
        label="Loading service…"
        error={error ? getErrorMessage(error) : undefined}
        onRetry={() => refetch()}
      />
    );
  }

  return (
    <DetailPage
      title={service.name}
      actions={
        <DetailActions
          label="Service actions"
          onLogs={() => setLogsOpen(true)}
          onUpdate={() =>
            navigate({
              to: "/projects/$projectId/services/$serviceId/edit",
              params: { projectId, serviceId },
            })
          }
          onDelete={() => setConfirmingDelete(true)}
        />
      }
    >
      <ResourceMetaCard
        meta={[
          { label: "Status", value: service.status, status: true },
          {
            label: "Public domain",
            value: service.public === false ? "Off (private)" : service.public_domain,
            mono: service.public !== false,
            href: service.public === false ? undefined : `https://${service.public_domain}`,
          },
          { label: "Private domain", value: service.private_domain, mono: true, copyable: true },
          { label: "Image", value: service.image, mono: true, copyable: true },
          { label: "Port", value: String(service.port) },
          { label: "Limits", value: SERVICE_RESOURCE_SUMMARY },
          { label: "Service ID", value: service.id, mono: true },
        ]}
      />

      <EnvVars env={service.env} />

      <DetailSection title="Volume">
        {volumeError && (
          <ErrorBanner
            className="mb-3"
            message={getErrorMessage(volumeError)}
            onRetry={() => refetchVolume()}
            retryLabel="Retry"
          />
        )}
        {volume ? (
          <div className="flex items-center justify-between gap-4 border-y border-[var(--color-border)] py-2 text-sm">
            <span className="min-w-0 break-all">
              <span className="font-mono">{volume.mount_path}</span>{" "}
              <span className="text-[var(--color-text-faint)]">{volume.storage_gb} GB</span>
            </span>
            <Button
              variant="danger"
              size="sm"
              disabled={detachVolume.isPending}
              onClick={() => detachVolume.mutate()}
            >
              {detachVolume.isPending ? "Detaching…" : "Detach"}
            </Button>
          </div>
        ) : (
          <form
            className="flex flex-wrap items-end gap-3"
            onSubmit={(e) => {
              e.preventDefault();
              attachVolume.mutate({ mount_path: mountPath, storage_gb: Number(storageGB) });
            }}
          >
            <div className="min-w-44 flex-1">
              <Label htmlFor="mount_path">Mount path</Label>
              <Input
                id="mount_path"
                required
                value={mountPath}
                onChange={(e) => setMountPath(e.target.value)}
                placeholder="/app/data"
                className="mt-2 font-mono"
              />
            </div>
            <div className="w-28">
              <Label htmlFor="storage_gb">Storage (GB)</Label>
              <Input
                id="storage_gb"
                type="number"
                required
                value={storageGB}
                onChange={(e) => setStorageGB(e.target.value)}
                className="mt-2"
              />
            </div>
            <Button type="submit" variant="outline" className="h-[42px]" disabled={attachVolume.isPending}>
              {attachVolume.isPending ? "Attaching…" : "Attach"}
            </Button>
          </form>
        )}
        {attachVolume.error && !volume && (
          <ErrorBanner className="mt-3" message={getErrorMessage(attachVolume.error)} />
        )}
        {detachVolume.error && (
          <ErrorBanner className="mt-3" message={getErrorMessage(detachVolume.error)} />
        )}
      </DetailSection>

      <DeleteConfirmDialog
        open={confirmingDelete}
        onOpenChange={setConfirmingDelete}
        resourceName={service.name}
        resourceLabel="service"
        pending={deleteService.isPending}
        error={deleteService.error ? getErrorMessage(deleteService.error) : undefined}
        onConfirm={() =>
          deleteService.mutate(service.id, {
            onSuccess: () => navigate({ to: "/projects/$projectId", params: { projectId } }),
          })
        }
      />

      <ServiceLogsDrawer
        open={logsOpen}
        onOpenChange={setLogsOpen}
        projectId={projectId}
        serviceId={service.id}
        serviceName={service.name}
      />
    </DetailPage>
  );
}

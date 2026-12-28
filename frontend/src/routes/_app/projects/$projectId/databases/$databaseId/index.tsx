import { useState } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useDatabase, useDatabaseUsage, useDeleteDatabase } from "@/lib/api/databases";
import {
  useDeletePreviewService,
  useProjectPreviewEnvironment,
} from "@/lib/api/previews";
import { getErrorMessage } from "@/lib/api/client";
import { ResourceMetaCard } from "@/components/resource-meta-card";
import { DeleteConfirmDialog } from "@/components/delete-confirm-dialog";
import { DatabaseLogsDrawer } from "@/components/database-logs-drawer";
import { DetailActions, DetailPage, PreviewNotice } from "@/components/detail-page";
import { EnvVars } from "@/components/env-vars";
import { LoadState } from "@/components/page-body";
import { formatBytes } from "@/lib/utils";
import { pageHead } from "@/lib/site";

export const Route = createFileRoute("/_app/projects/$projectId/databases/$databaseId/")({
  validateSearch: (search: Record<string, unknown>) => ({
    env: typeof search.env === "string" ? search.env : undefined,
  }),
  head: pageHead("Database"),
  component: DatabaseDetail,
});

function DatabaseDetail() {
  const { projectId, databaseId } = Route.useParams();
  const { env: previewEnvId } = Route.useSearch();
  const navigate = useNavigate();
  const previewDetail = useProjectPreviewEnvironment(projectId, previewEnvId ?? null);
  const previewEntry = previewDetail.data?.services.find(
    (s) => s.source_service_id === databaseId,
  );

  const { data: database, isLoading, error, refetch } = useDatabase(databaseId, {
    enabled: !previewEnvId,
  });
  const usage = useDatabaseUsage(databaseId, { enabled: !previewEnvId });
  const deleteDatabase = useDeleteDatabase(projectId);
  const deletePreview = useDeletePreviewService(projectId, previewEnvId ?? "");
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const [logsOpen, setLogsOpen] = useState(false);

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
                : "We couldn't find that database in this preview environment."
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
            An empty copy, with no production data.
          </PreviewNotice>
        }
        actions={
          <DetailActions
            label="Database actions"
            onDelete={() => setConfirmingDelete(true)}
          />
        }
      >
        <ResourceMetaCard
          meta={[
            { label: "Engine", value: previewEntry.engine },
            { label: "Port", value: String(previewEntry.port) },
            { label: "Database ID", value: previewEntry.source_service_id, mono: true },
          ]}
        />

        <EnvVars env={previewEntry.env} />

        <DeleteConfirmDialog
          open={confirmingDelete}
          onOpenChange={setConfirmingDelete}
          resourceName={previewEntry.service_name}
          resourceLabel="database"
          pending={deletePreview.isPending}
          error={deletePreview.error ? getErrorMessage(deletePreview.error) : undefined}
          onConfirm={() =>
            deletePreview.mutate(previewEntry.source_service_id, {
              onSuccess: () => navigate({ to: "/projects/$projectId", params: { projectId } }),
            })
          }
        />
      </DetailPage>
    );
  }

  if (error || isLoading || !database) {
    return (
      <LoadState
        label="Loading database…"
        error={error ? getErrorMessage(error) : undefined}
        onRetry={() => refetch()}
      />
    );
  }

  const usedSize = (bytes: number | undefined) => {
    if (usage.isLoading) return "…";
    return usage.data?.available && bytes !== undefined ? formatBytes(bytes) : "unavailable";
  };

  return (
    <DetailPage
      title={database.name}
      actions={
        <DetailActions
          label="Database actions"
          onLogs={() => setLogsOpen(true)}
          onUpdate={() =>
            navigate({
              to: "/projects/$projectId/databases/$databaseId/edit",
              params: { projectId, databaseId },
            })
          }
          onDelete={() => setConfirmingDelete(true)}
        />
      }
    >
      <ResourceMetaCard
        meta={[
          ...(database.status ? [{ label: "Status", value: database.status, status: true }] : []),
          ...(database.status_reason ? [{ label: "Detail", value: database.status_reason }] : []),
          { label: "Host", value: database.internal_domain, mono: true, copyable: true },
          { label: "Port", value: String(database.port) },
          { label: "Engine", value: database.engine },
          { label: "Storage", value: `${database.storage} GB` },
          { label: "Data size", value: usedSize(usage.data?.data_bytes) },
          { label: "WAL size", value: usedSize(usage.data?.wal_bytes) },
          { label: "Database ID", value: database.id, mono: true },
        ]}
      />

      <EnvVars
        env={database.env}
        emptyText={
          database.status && database.status !== "running"
            ? "Connection details aren't available yet."
            : undefined
        }
      />

      <DeleteConfirmDialog
        open={confirmingDelete}
        onOpenChange={setConfirmingDelete}
        resourceName={database.name}
        resourceLabel="database"
        pending={deleteDatabase.isPending}
        error={deleteDatabase.error ? getErrorMessage(deleteDatabase.error) : undefined}
        onConfirm={() =>
          deleteDatabase.mutate(database.id, {
            onSuccess: () => navigate({ to: "/projects/$projectId", params: { projectId } }),
          })
        }
      />

      <DatabaseLogsDrawer
        open={logsOpen}
        onOpenChange={setLogsOpen}
        projectId={projectId}
        databaseId={database.id}
        databaseName={database.name}
      />
    </DetailPage>
  );
}

import { useState } from "react";
import { MoreVertical, Pencil, Terminal, Trash2 } from "lucide-react";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { useDatabase, useDatabaseUsage, useDeleteDatabase } from "@/lib/api/databases";
import {
  useDeletePreviewService,
  useProjectPreviewEnvironment,
} from "@/lib/api/previews";
import { getErrorMessage } from "@/lib/api/client";
import { ResourceMetaCard } from "@/components/resource-meta-card";
import { CopyButton } from "@/components/copy-button";
import { cleanEnvValue, formatBytes, formatEnvLines } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuItem } from "@/components/ui/dropdown-menu";
import { DeleteConfirmDialog } from "@/components/delete-confirm-dialog";
import { ErrorBanner } from "@/components/error-banner";
import { DatabaseLogsDrawer } from "@/components/database-logs-drawer";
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
  // Preview copies render from the preview detail API, never the prod
  // endpoints — the prod handlers are prod-only.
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
    if (previewDetail.isLoading) {
      return (
        <main className="mx-auto max-w-4xl px-4 py-10 sm:px-6 lg:px-8">
          <p className="text-base text-[var(--color-text-faint)]">Loading preview…</p>
        </main>
      );
    }
    if (previewDetail.error || !previewEntry) {
      return (
        <main className="mx-auto max-w-4xl px-4 py-8 sm:px-6 lg:px-8">
          <ErrorBanner
            message={
              previewDetail.error
                ? getErrorMessage(previewDetail.error)
                : "We couldn't find that database in this preview environment."
            }
            onRetry={() => previewDetail.refetch()}
            retryLabel="Retry"
          />
        </main>
      );
    }

    return (
      <main className="mx-auto max-w-4xl px-4 py-10 sm:px-6 lg:px-8">
        <Link
          to="/projects/$projectId"
          params={{ projectId }}
          className="text-base text-[var(--color-text-muted)] hover:text-[var(--color-text)]"
        >
          ← Back to project
        </Link>
        <div className="mt-8 flex flex-wrap items-center gap-x-4 gap-y-1 rounded-md bg-[var(--color-surface-2)] px-5 py-3 text-sm text-[var(--color-text-muted)]">
          <span>
            Ephemeral preview {previewEntry.env_name} — empty copy, no production data.
          </span>
          <span className="font-mono text-[var(--color-text-faint)]">
            {previewDetail.data?.namespace}
          </span>
        </div>
        <div className="mt-8 flex flex-wrap items-center justify-between gap-3 border-b border-[var(--color-border)] pb-4">
          <h1 className="font-display text-2xl font-semibold tracking-tight">
            {previewEntry.service_name}
          </h1>
          <DropdownMenu
            trigger={
              <Button
                variant="ghost"
                size="icon"
                aria-label="Database actions"
                className="h-9 w-9 text-[var(--color-text-muted)]"
              >
                <MoreVertical className="h-5 w-5" />
              </Button>
            }
          >
            <DropdownMenuItem destructive onClick={() => setConfirmingDelete(true)}>
              <Trash2 className="h-4 w-4" />
              Delete
            </DropdownMenuItem>
          </DropdownMenu>
        </div>

        <div className="mt-6">
          <ResourceMetaCard
            meta={[
              { label: "Database ID", value: previewEntry.source_service_id, mono: true },
              { label: "Engine", value: previewEntry.engine, mono: true },
              { label: "Port", value: String(previewEntry.port), mono: true },
              { label: "PR", value: `#${previewEntry.pr}`, mono: true, href: previewEntry.pr_url || undefined },
            ]}
          />
        </div>

        <section className="mt-8">
          <div className="mb-3 flex items-center justify-between">
            <h2 className="font-display text-lg font-semibold text-[var(--color-text)]">
              Environment variables
            </h2>
            {Object.keys(previewEntry.env ?? {}).length > 0 && (
              <CopyButton
                label="Copy all environment variables"
                value={formatEnvLines(previewEntry.env)}
              />
            )}
          </div>
          {Object.keys(previewEntry.env ?? {}).length > 0 ? (
            <div className="overflow-hidden rounded-lg border border-[var(--color-border)] bg-[var(--color-surface)]">
              {Object.entries(previewEntry.env).map(([key, value]) => (
                <CopyButton
                  key={key}
                  label={`Copy ${key}=${value}`}
                  value={`${key}=${cleanEnvValue(value)}`}
                  className="border-t border-[var(--color-border)] first:border-t-0"
                >
                  <span className="text-[var(--color-text)]">{key}</span>
                  <span className="text-[var(--color-text-faint)]">={cleanEnvValue(value)}</span>
                </CopyButton>
              ))}
            </div>
          ) : (
            <p className="text-base text-[var(--color-text-faint)]">
              No environment variables set.
            </p>
          )}
        </section>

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
      </main>
    );
  }

  if (error) {
    return (
      <main className="mx-auto max-w-4xl px-4 py-8 sm:px-6 lg:px-8">
        <ErrorBanner
          message={getErrorMessage(error)}
          onRetry={() => refetch()}
          retryLabel="Retry"
        />
      </main>
    );
  }

  if (isLoading || !database) {
    return (
      <main className="mx-auto max-w-4xl px-4 py-10 sm:px-6 lg:px-8">
        <p className="text-base text-[var(--color-text-faint)]">Loading database…</p>
      </main>
    );
  }

  // No percentage of the storage size: not every storage class enforces it.
  const usedSize = (bytes: number | undefined) => {
    if (usage.isLoading) return "…";
    return usage.data?.available && bytes !== undefined ? formatBytes(bytes) : "unavailable";
  };

  return (
    <main className="mx-auto max-w-4xl px-4 py-10 sm:px-6 lg:px-8">
      <Link
        to="/projects/$projectId"
        params={{ projectId }}
        className="text-base text-[var(--color-text-muted)] hover:text-[var(--color-text)]"
      >
        ← Back to project
      </Link>
      <div className="mt-8 flex flex-wrap items-center justify-between gap-3 border-b border-[var(--color-border)] pb-4">
        <h1 className="font-display text-2xl font-semibold tracking-tight">
          {database.name}
        </h1>
        <DropdownMenu
          trigger={
            <Button
              variant="ghost"
              size="icon"
              aria-label="Database actions"
              className="h-9 w-9 text-[var(--color-text-muted)]"
            >
              <MoreVertical className="h-5 w-5" />
            </Button>
          }
        >
          <DropdownMenuItem onClick={() => setLogsOpen(true)}>
            <Terminal className="h-4 w-4" />
            View logs
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() =>
              navigate({
                to: "/projects/$projectId/databases/$databaseId/edit",
                params: { projectId, databaseId },
              })
            }
          >
            <Pencil className="h-4 w-4" />
            Update
          </DropdownMenuItem>
          <div className="my-1 h-px bg-[var(--color-border)]" aria-hidden="true" />
          <DropdownMenuItem destructive onClick={() => setConfirmingDelete(true)}>
            <Trash2 className="h-4 w-4" />
            Delete
          </DropdownMenuItem>
        </DropdownMenu>
      </div>

      <div className="mt-6">
        <ResourceMetaCard
          meta={[
            ...(database.status ? [{ label: "Status", value: database.status, status: true }] : []),
            ...(database.status_reason ? [{ label: "Status detail", value: database.status_reason }] : []),
            { label: "Database ID", value: database.id, mono: true },
            { label: "Engine", value: database.engine, mono: true },
            { label: "Internal host", value: database.internal_domain, mono: true, copyable: true },
            { label: "Port", value: String(database.port), mono: true },
            { label: "Storage", value: `${database.storage} GB`, mono: true },
            { label: "Data size", value: usedSize(usage.data?.data_bytes), mono: true },
            { label: "WAL size", value: usedSize(usage.data?.wal_bytes), mono: true },
          ]}
        />
      </div>

      <section className="mt-8">
        <div className="mb-3 flex items-center justify-between">
          <h2 className="font-display text-lg font-semibold text-[var(--color-text)]">
            Environment variables
          </h2>
          {Object.keys(database.env ?? {}).length > 0 && (
            <CopyButton
              label="Copy all environment variables"
              value={formatEnvLines(database.env)}
            />
          )}
        </div>
        {Object.keys(database.env ?? {}).length > 0 ? (
          <div className="overflow-hidden rounded-lg border border-[var(--color-border)] bg-[var(--color-surface)]">
            {Object.entries(database.env).map(([key, value]) => (
              <CopyButton
                key={key}
                label={`Copy ${key}=${value}`}
                value={`${key}=${cleanEnvValue(value)}`}
                className="border-t border-[var(--color-border)] first:border-t-0"
              >
                <span className="text-[var(--color-text)]">{key}</span>
                <span className="text-[var(--color-text-faint)]">={cleanEnvValue(value)}</span>
              </CopyButton>
            ))}
          </div>
        ) : (
          <p className="text-base text-[var(--color-text-faint)]">
            {database.status && database.status !== "running"
              ? "Connection details aren't available yet."
              : "No environment variables set."}
          </p>
        )}
      </section>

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
    </main>
  );
}

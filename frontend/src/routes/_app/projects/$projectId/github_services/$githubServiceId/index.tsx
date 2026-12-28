import { useState } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useDeleteGithubService, useGithubService, useRedeployGithubService } from "@/lib/api/github";
import {
  useDeletePreviewService,
  useProjectPreviewEnvironment,
} from "@/lib/api/previews";
import { getErrorMessage } from "@/lib/api/client";
import { ResourceMetaCard } from "@/components/resource-meta-card";
import { DeleteConfirmDialog } from "@/components/delete-confirm-dialog";
import { ErrorBanner } from "@/components/error-banner";
import { GithubServiceLogsDrawer } from "@/components/github-service-logs-drawer";
import { PreviewServiceEditDialog } from "@/components/preview-service-edit-dialog";
import { SERVICE_RESOURCE_SUMMARY } from "@/lib/resource-limits";
import { DetailActions, DetailPage, PreviewNotice } from "@/components/detail-page";
import { EnvVars } from "@/components/env-vars";
import { LoadState } from "@/components/page-body";
import { pageHead } from "@/lib/site";

export const Route = createFileRoute("/_app/projects/$projectId/github_services/$githubServiceId/")({
  validateSearch: (search: Record<string, unknown>) => ({
    env: typeof search.env === "string" ? search.env : undefined,
  }),
  head: pageHead("GitHub service"),
  component: GithubServiceDetail,
});

function GithubServiceDetail() {
  const { projectId, githubServiceId } = Route.useParams();
  const { env: previewEnvId } = Route.useSearch();
  const navigate = useNavigate();
  const previewDetail = useProjectPreviewEnvironment(projectId, previewEnvId ?? null);
  const previewEntry = previewDetail.data?.services.find(
    (s) => s.source_service_id === githubServiceId,
  );

  const { data: service, isLoading, error, refetch } = useGithubService(githubServiceId, {
    enabled: !previewEnvId,
  });
  const deleteGithubService = useDeleteGithubService(projectId);
  const deletePreview = useDeletePreviewService(projectId, previewEnvId ?? "");
  const redeployGithubService = useRedeployGithubService(projectId, githubServiceId);
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const [logsOpen, setLogsOpen] = useState(false);
  const [editingPreview, setEditingPreview] = useState(false);
  const isDeploying =
    service?.status === "building" || service?.status === "deploying" || redeployGithubService.isPending;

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
            {
              label: "Repository",
              value: previewEntry.repo_name,
              mono: true,
              href: `https://github.com/${previewEntry.repo_name}`,
            },
            { label: "Branch", value: previewEntry.branch || "main", mono: true },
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

        <GithubServiceLogsDrawer
          open={logsOpen}
          onOpenChange={setLogsOpen}
          projectId={projectId}
          githubServiceId={previewEntry.source_service_id}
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
          onRedeploy={() => {
            if (isDeploying) return;
            redeployGithubService.mutate(undefined, { onSuccess: () => setLogsOpen(true) });
          }}
          redeploying={isDeploying}
          onUpdate={() =>
            navigate({
              to: "/projects/$projectId/github_services/$githubServiceId/edit",
              params: { projectId, githubServiceId },
            })
          }
          onDelete={() => setConfirmingDelete(true)}
        />
      }
    >
      {redeployGithubService.error && (
        <ErrorBanner className="mb-4" message={getErrorMessage(redeployGithubService.error)} />
      )}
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
          {
            label: "Repository",
            value: service.repo_name,
            mono: true,
            href: `https://github.com/${service.repo_name}`,
          },
          { label: "Branch", value: service.branch || "main", mono: true },
          { label: "Root directory", value: service.root_dir || ".", mono: true },
          { label: "Port", value: String(service.port) },
          { label: "Limits", value: SERVICE_RESOURCE_SUMMARY },
          { label: "Service ID", value: service.id, mono: true },
        ]}
      />

      <EnvVars env={service.env} />

      <DeleteConfirmDialog
        open={confirmingDelete}
        onOpenChange={setConfirmingDelete}
        resourceName={service.name}
        resourceLabel="service"
        pending={deleteGithubService.isPending}
        error={deleteGithubService.error ? getErrorMessage(deleteGithubService.error) : undefined}
        onConfirm={() =>
          deleteGithubService.mutate(service.id, {
            onSuccess: () => navigate({ to: "/projects/$projectId", params: { projectId } }),
          })
        }
      />

      <GithubServiceLogsDrawer
        open={logsOpen}
        onOpenChange={setLogsOpen}
        projectId={projectId}
        githubServiceId={service.id}
        serviceName={service.name}
      />
    </DetailPage>
  );
}

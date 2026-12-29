import { useEffect, useMemo, useState } from "react";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import {
  ArrowUpFromLine,
  ChevronDown,
  Database as DatabaseIcon,
  FileCode,
  Github,
  Layers,
  Pencil,
  Plus,
  Server,
  Trash2,
} from "lucide-react";
import { useProject } from "@/lib/api/projects";
import { useDeleteService, useDeleteServices, useServices } from "@/lib/api/services";
import { useDatabases, useDeleteDatabase, useDeleteDatabases } from "@/lib/api/databases";
import {
  useDeleteGithubService,
  useDeleteGithubServices,
  useGithubServices,
} from "@/lib/api/github";
import { environmentSearch, isPreview, isProduction, useCurrentEnvironment } from "@/lib/api/environments";
import { getErrorMessage } from "@/lib/api/client";
import { NewEnvironmentDialog } from "@/components/new-environment-dialog";
import { ResourceRow } from "@/components/resource-row";
import { ResourceStatusBar } from "@/components/resource-status-bar";
import { DeleteConfirmDialog } from "@/components/delete-confirm-dialog";
import { BulkDeleteConfirmDialog } from "@/components/bulk-delete-confirm-dialog";
import { ErrorBanner } from "@/components/error-banner";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuItem } from "@/components/ui/dropdown-menu";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import { SERVICE_RESOURCE_SUMMARY } from "@/lib/resource-limits";
import { Checkbox } from "@/components/ui/checkbox";
import type { Service, Database, GithubService } from "@/lib/api/types";

export const Route = createFileRoute("/projects/$projectId/")({
  component: ProjectDetail,
});

type Resource =
  | { kind: "service"; data: Service }
  | { kind: "database"; data: Database }
  | { kind: "github_service"; data: GithubService };

function ProjectDetail() {
  const { projectId } = Route.useParams();
  const navigate = useNavigate();
  const { data: project } = useProject(projectId);
  const {
    data: environments,
    env,
    environment,
    error: environmentsError,
    refetch: refetchEnvironments,
  } = useCurrentEnvironment(projectId);
  const search = { env };
  const preview = isPreview(environment);
  // Such as a preview whose pull request was closed.
  const isGone = !!environments && !environment;
  const {
    data: services,
    isLoading: servicesLoading,
    error: servicesError,
    refetch: refetchServices,
  } = useServices(projectId, env);
  const {
    data: databases,
    isLoading: databasesLoading,
    error: databasesError,
    refetch: refetchDatabases,
  } = useDatabases(projectId, env);
  const {
    data: githubServices,
    isLoading: githubServicesLoading,
    error: githubServicesError,
    refetch: refetchGithubServices,
  } = useGithubServices(projectId, env);

  const deleteService = useDeleteService(projectId);
  const deleteDatabase = useDeleteDatabase(projectId);
  const deleteServices = useDeleteServices(projectId);
  const deleteDatabases = useDeleteDatabases(projectId);
  const deleteGithubService = useDeleteGithubService(projectId);
  const deleteGithubServices = useDeleteGithubServices(projectId);
  const [pendingService, setPendingService] = useState<Service | null>(null);
  const [pendingDatabase, setPendingDatabase] = useState<Database | null>(null);
  const [pendingGithubService, setPendingGithubService] = useState<GithubService | null>(null);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [pendingBulk, setPendingBulk] = useState<Resource[] | null>(null);
  const [bulkError, setBulkError] = useState<string | null>(null);
  const [creatingEnvironment, setCreatingEnvironment] = useState(false);
  useEffect(() => setSelectedIds(new Set()), [env]);

  const isLoading = servicesLoading || databasesLoading || githubServicesLoading;

  const resources = useMemo<Resource[]>(() => {
    const items: Resource[] = [
      ...(services ?? []).map((s) => ({ kind: "service" as const, data: s })),
      ...(databases ?? []).map((d) => ({ kind: "database" as const, data: d })),
      ...(githubServices ?? []).map((g) => ({ kind: "github_service" as const, data: g })),
    ];
    return items.sort(
      (a, b) => new Date(b.data.created_at).getTime() - new Date(a.data.created_at).getTime(),
    );
  }, [services, databases, githubServices]);

  // The pull request can be in any of them, so only link to it if there's one.
  const repos = new Set((githubServices ?? []).map((g) => g.repo_name));

  const runningCount =
    (services ?? []).filter((s) => s.status === "running").length +
    (githubServices ?? []).filter((s) => s.status === "running").length;

  const allSelected = resources.length > 0 && selectedIds.size === resources.length;

  const toggleSelect = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) {
        next.delete(id);
      } else {
        next.add(id);
      }
      return next;
    });
  };

  const toggleSelectAll = () => {
    setSelectedIds(allSelected ? new Set() : new Set(resources.map((r) => r.data.id)));
  };

  const selectedResources = resources.filter((r) => selectedIds.has(r.data.id));
  const bulkPending =
    deleteServices.isPending || deleteDatabases.isPending || deleteGithubServices.isPending;

  const onBulkConfirm = () => {
    if (!pendingBulk) return;
    const remaining = new Set(selectedIds);
    const serviceIds = pendingBulk
      .filter((r): r is Resource & { kind: "service" } => r.kind === "service")
      .map((r) => r.data.id);
    const databaseIds = pendingBulk
      .filter((r): r is Resource & { kind: "database" } => r.kind === "database")
      .map((r) => r.data.id);
    const githubServiceIds = pendingBulk
      .filter((r): r is Resource & { kind: "github_service" } => r.kind === "github_service")
      .map((r) => r.data.id);

    if (serviceIds.length > 0) {
      deleteServices.mutate(serviceIds, {
        onSuccess: (data) => {
          data.deleted.forEach((id) => remaining.delete(id));
          setSelectedIds(new Set(remaining));
          if (data.failed.length > 0) {
            setBulkError(
              `Couldn't delete ${data.failed.length} service${data.failed.length === 1 ? "" : "s"}.`,
            );
          } else if (remaining.size === 0 && githubServiceIds.length === 0 && databaseIds.length === 0) {
            setPendingBulk(null);
            setBulkError(null);
          } else if (remaining.size === 0) {
            // wait for other mutations
          }
        },
      });
    }

    if (databaseIds.length > 0) {
      deleteDatabases.mutate(databaseIds, {
        onSuccess: (data) => {
          data.deleted.forEach((id) => remaining.delete(id));
          setSelectedIds(new Set(remaining));
          if (data.failed.length > 0) {
            setBulkError(
              `Couldn't delete ${data.failed.length} database${data.failed.length === 1 ? "" : "s"}.`,
            );
          } else if (remaining.size === 0) {
            setPendingBulk(null);
            setBulkError(null);
          }
        },
      });
    }

    if (githubServiceIds.length > 0) {
      deleteGithubServices.mutate(githubServiceIds, {
        onSuccess: (data) => {
          data.deleted.forEach((id) => remaining.delete(id));
          setSelectedIds(new Set(remaining));
          if (data.failed.length > 0) {
            setBulkError(
              `Couldn't delete ${data.failed.length} GitHub service${data.failed.length === 1 ? "" : "s"}.`,
            );
          } else if (remaining.size === 0) {
            setPendingBulk(null);
            setBulkError(null);
          }
        },
      });
    }
  };

  return (
    <main className="mx-auto max-w-6xl px-4 py-10 sm:px-6 lg:px-8">
      <PageHeader
        title={
          <span className="inline-flex items-center gap-3">
            {project?.name ?? projectId}
            <Link
              to="/projects/$projectId/edit"
              params={{ projectId }}
              search={search}
              aria-label="Rename project"
              className="text-[var(--color-text-faint)] transition-colors hover:text-[var(--color-accent)]"
            >
              <Pencil className="h-5 w-5" />
            </Link>
          </span>
        }
        description="Everything deployed in this project"
      >
        {environment && !preview && !isProduction(environment) && (
          <Link
            to="/projects/$projectId/environments/$environmentId/promote"
            params={{ projectId, environmentId: environment.id }}
            search={search}
          >
            <Button size="sm">
              <ArrowUpFromLine className="h-4 w-4" />
              Promote
            </Button>
          </Link>
        )}
        {preview && repos.size === 1 && (
          <a
            href={`https://github.com/${[...repos][0]}/pull/${environment?.pr}`}
            target="_blank"
            rel="noreferrer"
          >
            <Button variant="outline" size="sm">
              <Github className="h-4 w-4" />
              Pull request #{environment?.pr}
            </Button>
          </a>
        )}
        <Link to="/projects/$projectId/environments" params={{ projectId }} search={search}>
          <Button variant="outline" size="sm">
            <Layers className="h-4 w-4" />
            Environments
          </Button>
        </Link>
        {!preview && (
          <Link to="/projects/$projectId/config" params={{ projectId }} search={search}>
            <Button variant="outline" size="sm">
              <FileCode className="h-4 w-4" />
              Config
            </Button>
          </Link>
        )}
      </PageHeader>

      <div className="mt-10 mb-4 flex flex-wrap items-end justify-between gap-4">
        <div className="flex items-center gap-3">
          {resources.length > 0 && (
            <Checkbox
              aria-label={allSelected ? "Deselect all resources" : "Select all resources"}
              checked={allSelected}
              onChange={toggleSelectAll}
            />
          )}
          <h2 className="text-lg font-medium text-[var(--color-text-muted)]">
            Resources{" "}
            <span className="text-[var(--color-text-faint)]">· {resources.length} total</span>
          </h2>
        </div>
        <div className="flex flex-wrap items-end gap-3">
          <div className="w-64">
            <Label htmlFor="environment">Environment</Label>
            <Select
              id="environment"
              value={environment?.id ?? ""}
              onChange={(e) => {
                const chosen = environments?.find((env) => env.id === e.target.value);
                if (!chosen) return;
                navigate({
                  to: "/projects/$projectId",
                  params: { projectId },
                  search: environmentSearch(chosen),
                });
              }}
              className="mt-2"
            >
              {!environment && <option value="">{isGone ? "Not found" : "…"}</option>}
              {environments?.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </Select>
          </div>
          {!preview && !isGone && (
            <DropdownMenu
              trigger={
                <Button size="sm">
                  <Plus className="h-4 w-4" />
                  New
                  <ChevronDown className="h-4 w-4 opacity-60" />
                </Button>
              }
            >
              <DropdownMenuItem
                onClick={() =>
                  navigate({
                    to: "/projects/$projectId/services/new",
                    params: { projectId },
                    search,
                  })
                }
              >
                <Server className="h-4 w-4" />
                Service
              </DropdownMenuItem>
              <DropdownMenuItem
                onClick={() =>
                  navigate({
                    to: "/projects/$projectId/github_services/new",
                    params: { projectId },
                    search,
                  })
                }
              >
                <Github className="h-4 w-4" />
                GitHub Service
              </DropdownMenuItem>
              <DropdownMenuItem
                onClick={() =>
                  navigate({
                    to: "/projects/$projectId/databases/new",
                    params: { projectId },
                    search,
                  })
                }
              >
                <DatabaseIcon className="h-4 w-4" />
                Database
              </DropdownMenuItem>
              <div className="my-1 h-px bg-[var(--color-border)]" aria-hidden="true" />
              <DropdownMenuItem onClick={() => setCreatingEnvironment(true)}>
                <Layers className="h-4 w-4" />
                Environment
              </DropdownMenuItem>
            </DropdownMenu>
          )}
        </div>
      </div>

      {environmentsError && (
        <ErrorBanner
          className="mb-4"
          message={getErrorMessage(environmentsError)}
          onRetry={() => refetchEnvironments()}
          retryLabel="Retry"
        />
      )}

      {isGone && (
        <div className="rounded-lg border border-dashed border-[var(--color-border-strong)] p-16 text-center text-base text-[var(--color-text-muted)]">
          This environment doesn&apos;t exist anymore. Previews are deleted when their pull request
          closes.{" "}
          <Link
            to="/projects/$projectId"
            params={{ projectId }}
            className="text-[var(--color-accent)] hover:text-[var(--color-accent-hover)]"
          >
            Go to production
          </Link>
        </div>
      )}

      {selectedIds.size > 0 && (
        <div className="mb-4 flex items-center justify-between gap-4 rounded-md bg-[var(--color-surface-2)] px-5 py-3">
          <span className="font-mono text-sm text-[var(--color-text-muted)]">
            {selectedIds.size} selected
          </span>
          <Button
            variant="danger"
            size="sm"
            onClick={() => {
              setPendingBulk(selectedResources);
              setBulkError(null);
            }}
          >
            <Trash2 className="h-4 w-4" />
            Delete selected
          </Button>
        </div>
      )}

      {!isGone && isLoading && (
        <p className="text-base text-[var(--color-text-faint)]">loading resources…</p>
      )}

      {!isGone && servicesError && (
        <ErrorBanner
          className="mb-4"
          message={getErrorMessage(servicesError)}
          onRetry={() => refetchServices()}
          retryLabel="Retry"
        />
      )}

      {!isGone && databasesError && (
        <ErrorBanner
          className="mb-4"
          message={getErrorMessage(databasesError)}
          onRetry={() => refetchDatabases()}
          retryLabel="Retry"
        />
      )}

      {!isGone && githubServicesError && (
        <ErrorBanner
          className="mb-4"
          message={getErrorMessage(githubServicesError)}
          onRetry={() => refetchGithubServices()}
          retryLabel="Retry"
        />
      )}

      {!isGone && !isLoading && !servicesError && !databasesError && !githubServicesError && resources.length === 0 && (
        <div className="rounded-lg border border-dashed border-[var(--color-border-strong)] p-16 text-center text-base text-[var(--color-text-muted)]">
          Nothing deployed yet — spin up a service or provision a database to get started.
        </div>
      )}

      {resources.length > 0 && (
        <>
          <div className="rounded-lg border border-[var(--color-border)] bg-[var(--color-surface)]">
            {resources.map((resource) =>
              resource.kind === "service" ? (
                <ResourceRow
                  key={`svc-${resource.data.id}`}
                  icon={<Server className="h-5 w-5" />}
                  name={resource.data.name}
                  status={resource.data.status}
                  runtime={resource.data.image}
                  subtitle={SERVICE_RESOURCE_SUMMARY}
                  size={`:${resource.data.port}`}
                  domain={resource.data.public === false ? "private" : resource.data.public_domain}
                  domainHref={
                    resource.data.public !== false && resource.data.public_domain ? `https://${resource.data.public_domain}` : undefined
                  }
                  detailHref={`/projects/${projectId}/services/${resource.data.id}`}
                  detailSearch={search}
                  onUpdate={() =>
                    navigate({
                      to: "/projects/$projectId/services/$serviceId/edit",
                      params: {
                        projectId,
                        serviceId: resource.data.id,
                      },
                      search,
                    })
                  }
                  onDelete={() => setPendingService(resource.data)}
                  selected={selectedIds.has(resource.data.id)}
                  onToggleSelect={() => toggleSelect(resource.data.id)}
                />
              ) : resource.kind === "github_service" ? (
                <ResourceRow
                  key={`gh-${resource.data.id}`}
                  icon={<Github className="h-5 w-5" />}
                  name={resource.data.name}
                  status={resource.data.status}
                  runtime={resource.data.repo_name}
                  subtitle={[
                    resource.data.commit_sha
                      ? `${resource.data.branch}@${resource.data.commit_sha.slice(0, 7)}`
                      : resource.data.branch,
                    `root:${resource.data.root_dir}`,
                    SERVICE_RESOURCE_SUMMARY,
                  ].join(" · ")}
                  size={`:${resource.data.port}`}
                  domain={resource.data.public === false ? "private" : resource.data.public_domain}
                  domainHref={
                    resource.data.public !== false && resource.data.public_domain ? `https://${resource.data.public_domain}` : undefined
                  }
                  privateDomain={resource.data.private_domain}
                  detailHref={`/projects/${projectId}/github_services/${resource.data.id}`}
                  detailSearch={search}
                  onUpdate={() =>
                    navigate({
                      to: "/projects/$projectId/github_services/$githubServiceId/edit",
                      params: { projectId, githubServiceId: resource.data.id },
                      search,
                    })
                  }
                  onDelete={() => setPendingGithubService(resource.data)}
                  selected={selectedIds.has(resource.data.id)}
                  onToggleSelect={() => toggleSelect(resource.data.id)}
                />
              ) : (
                <ResourceRow
                  key={`db-${resource.data.id}`}
                  icon={<DatabaseIcon className="h-5 w-5" />}
                  name={resource.data.name}
                  status={resource.data.status}
                  runtime={resource.data.engine}
                  subtitle={resource.data.status === "running" ? undefined : resource.data.status_reason}
                  size={`${resource.data.storage} GB`}
                  domain={resource.data.internal_domain || "internal"}
                  detailHref={`/projects/${projectId}/databases/${resource.data.id}`}
                  detailSearch={search}
                  onUpdate={preview ? undefined : () =>
                    navigate({
                      to: "/projects/$projectId/databases/$databaseId/edit",
                      params: {
                        projectId,
                        databaseId: resource.data.id,
                      },
                      search,
                    })
                  }
                  onDelete={() => setPendingDatabase(resource.data)}
                  selected={selectedIds.has(resource.data.id)}
                  onToggleSelect={() => toggleSelect(resource.data.id)}
                />
              ),
            )}
          </div>

          <ResourceStatusBar
            serviceCount={(services?.length ?? 0) + (githubServices?.length ?? 0)}
            databaseCount={databases?.length ?? 0}
            runningCount={runningCount}
            projectId={projectId}
          />
        </>
      )}

      <DeleteConfirmDialog
        open={!!pendingService}
        onOpenChange={(open) => !open && setPendingService(null)}
        resourceName={pendingService?.name ?? ""}
        resourceLabel="service"
        pending={deleteService.isPending}
        error={deleteService.error ? getErrorMessage(deleteService.error) : undefined}
        onConfirm={() => {
          if (!pendingService) return;
          deleteService.mutate(pendingService.id, {
            onSuccess: () => setPendingService(null),
          });
        }}
      />

      <DeleteConfirmDialog
        open={!!pendingDatabase}
        onOpenChange={(open) => !open && setPendingDatabase(null)}
        resourceName={pendingDatabase?.name ?? ""}
        resourceLabel="database"
        pending={deleteDatabase.isPending}
        error={deleteDatabase.error ? getErrorMessage(deleteDatabase.error) : undefined}
        onConfirm={() => {
          if (!pendingDatabase) return;
          deleteDatabase.mutate(pendingDatabase.id, {
            onSuccess: () => setPendingDatabase(null),
          });
        }}
      />

      <DeleteConfirmDialog
        open={!!pendingGithubService}
        onOpenChange={(open) => !open && setPendingGithubService(null)}
        resourceName={pendingGithubService?.name ?? ""}
        resourceLabel="GitHub service"
        pending={deleteGithubService.isPending}
        error={deleteGithubService.error ? getErrorMessage(deleteGithubService.error) : undefined}
        onConfirm={() => {
          if (!pendingGithubService) return;
          deleteGithubService.mutate(pendingGithubService.id, {
            onSuccess: () => setPendingGithubService(null),
          });
        }}
      />

      <BulkDeleteConfirmDialog
        open={!!pendingBulk}
        onOpenChange={(open) => !open && setPendingBulk(null)}
        resourceNames={pendingBulk?.map((r) => r.data.name) ?? []}
        pending={bulkPending}
        error={bulkError}
        onConfirm={onBulkConfirm}
      />

      {creatingEnvironment && (
        <NewEnvironmentDialog
          projectId={projectId}
          onClose={() => setCreatingEnvironment(false)}
          onCreated={(created) => {
            setCreatingEnvironment(false);
            navigate({
              to: "/projects/$projectId",
              params: { projectId },
              search: environmentSearch(created),
            });
          }}
        />
      )}
    </main>
  );
}

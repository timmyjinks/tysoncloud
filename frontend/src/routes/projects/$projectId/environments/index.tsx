import { useState } from "react";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { ArrowUpFromLine, MoreVertical, Pencil, Plus, Trash2 } from "lucide-react";
import {
  environmentSearch,
  isPreview,
  isProduction,
  useDeleteEnvironment,
  useEnvironments,
  useRenameEnvironment,
} from "@/lib/api/environments";
import { useProject, useUpdateProject } from "@/lib/api/projects";
import { getErrorMessage } from "@/lib/api/client";
import { formatDate } from "@/lib/utils";
import type { Environment } from "@/lib/api/types";
import { ErrorBanner } from "@/components/error-banner";
import { NewEnvironmentDialog } from "@/components/new-environment-dialog";
import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { DropdownMenu, DropdownMenuItem } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";

export const Route = createFileRoute("/projects/$projectId/environments/")({
  component: EnvironmentsPage,
});

function EnvironmentsPage() {
  const { projectId } = Route.useParams();
  const { env } = Route.useSearch();
  const navigate = useNavigate();
  const { data: environments, isLoading, error, refetch } = useEnvironments(projectId);
  const [creating, setCreating] = useState(false);
  const [renaming, setRenaming] = useState<Environment | null>(null);
  const [deleting, setDeleting] = useState<Environment | null>(null);

  return (
    <main className="mx-auto max-w-4xl px-4 py-10 sm:px-6 lg:px-8">
      <Link
        to="/projects/$projectId"
        params={{ projectId }}
        search={environments?.some((e) => e.id === env) ? { env } : {}}
        className="text-base text-[var(--color-text-muted)] hover:text-[var(--color-accent)]"
      >
        ← Back to project
      </Link>
      <div className="mt-5">
        <PageHeader
          title="Environments"
          description="Separate copies of this project, each with its own services and databases"
        >
          <Button size="sm" onClick={() => setCreating(true)}>
            <Plus className="h-4 w-4" />
            New environment
          </Button>
        </PageHeader>
      </div>

      {isLoading && (
        <p className="text-base text-[var(--color-text-faint)]">loading environments…</p>
      )}
      {error && (
        <ErrorBanner message={getErrorMessage(error)} onRetry={() => refetch()} retryLabel="Retry" />
      )}

      {environments && (
        <>
          <ul className="divide-y divide-[var(--color-border)] rounded-lg border border-[var(--color-border)] bg-[var(--color-surface)]">
            {environments.map((environment) => (
              <li key={environment.id} className="flex items-center gap-4 px-5 py-4">
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-3">
                    <Link
                      to="/projects/$projectId"
                      params={{ projectId }}
                      search={environmentSearch(environment)}
                      className="truncate font-mono text-lg font-medium text-[var(--color-text)] hover:text-[var(--color-accent)]"
                    >
                      {environment.name}
                    </Link>
                    {isPreview(environment) && <Badge>Pull request #{environment.pr}</Badge>}
                  </div>
                  <p
                    title={environment.namespace}
                    className="mt-0.5 truncate font-mono text-sm text-[var(--color-text-faint)]"
                  >
                    {environment.namespace}
                  </p>
                </div>
                <div className="shrink-0 text-right text-sm text-[var(--color-text-muted)]">
                  <p>
                    {environment.resources} resource{environment.resources === 1 ? "" : "s"}
                  </p>
                  <p className="text-[var(--color-text-faint)]">
                    Created {formatDate(environment.created_at)}
                  </p>
                </div>
                {isProduction(environment) ? (
                  <span className="w-9 shrink-0" />
                ) : (
                  <DropdownMenu
                    trigger={
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={`Actions for ${environment.name}`}
                        className="h-9 w-9 shrink-0 text-[var(--color-text-faint)]"
                      >
                        <MoreVertical className="h-5 w-5" />
                      </Button>
                    }
                  >
                    {!isPreview(environment) && (
                      <>
                        <DropdownMenuItem
                          onClick={() =>
                            navigate({
                              to: "/projects/$projectId/environments/$environmentId/promote",
                              params: { projectId, environmentId: environment.id },
                              search: environmentSearch(environment),
                            })
                          }
                        >
                          <ArrowUpFromLine className="h-4 w-4" />
                          Promote
                        </DropdownMenuItem>
                        <DropdownMenuItem onClick={() => setRenaming(environment)}>
                          <Pencil className="h-4 w-4" />
                          Rename
                        </DropdownMenuItem>
                        <div className="my-1 h-px bg-[var(--color-border)]" aria-hidden="true" />
                      </>
                    )}
                    <DropdownMenuItem destructive onClick={() => setDeleting(environment)}>
                      <Trash2 className="h-4 w-4" />
                      Delete
                    </DropdownMenuItem>
                  </DropdownMenu>
                )}
              </li>
            ))}
          </ul>

          <PreviewBase projectId={projectId} environments={environments} />
        </>
      )}

      {creating && (
        <NewEnvironmentDialog
          projectId={projectId}
          onClose={() => setCreating(false)}
          onCreated={(environment) =>
            navigate({
              to: "/projects/$projectId",
              params: { projectId },
              search: environmentSearch(environment),
            })
          }
        />
      )}
      {renaming && (
        <RenameDialog
          projectId={projectId}
          environment={renaming}
          onClose={() => setRenaming(null)}
        />
      )}
      {deleting && (
        <DeleteDialog
          projectId={projectId}
          environment={deleting}
          onClose={() => setDeleting(null)}
        />
      )}
    </main>
  );
}

function PreviewBase({ projectId, environments }: { projectId: string; environments: Environment[] }) {
  const { data: project } = useProject(projectId);
  const updateProject = useUpdateProject(projectId);
  const production = environments.find(isProduction);
  if (!project) return null;

  return (
    <section className="mt-10">
      <h2 className="font-display text-lg font-semibold text-[var(--color-text)]">
        Pull request previews
      </h2>
      <p className="mt-1 text-base text-[var(--color-text-muted)]">
        Each pull request gets its own copy of the environment you choose here, with empty
        databases. Secrets are copied too, so choose one whose keys are safe to use in previews. Pull
        requests on repositories that it doesn&apos;t use get no preview.
      </p>
      <div className="mt-4 max-w-xs">
        <Label htmlFor="preview-base">Previews copy</Label>
        <Select
          id="preview-base"
          value={
            (updateProject.isPending && updateProject.variables.preview_base_environment_id) ||
            project.preview_base_environment_id ||
            production?.id
          }
          disabled={updateProject.isPending}
          onChange={(e) => updateProject.mutate({ preview_base_environment_id: e.target.value })}
          className="mt-2"
        >
          {environments
            .filter((e) => !isPreview(e))
            .map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
        </Select>
      </div>
      {updateProject.error && (
        <ErrorBanner className="mt-3" message={getErrorMessage(updateProject.error)} />
      )}
    </section>
  );
}

type EnvironmentDialogProps = {
  projectId: string;
  environment: Environment;
  onClose: () => void;
};

function RenameDialog({ projectId, environment, onClose }: EnvironmentDialogProps) {
  const rename = useRenameEnvironment(projectId);
  const [name, setName] = useState(environment.name);

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <h3 className="font-display text-2xl font-semibold text-[var(--color-text)]">
          Rename environment
        </h3>
        <form
          className="mt-5"
          onSubmit={(e) => {
            e.preventDefault();
            rename.mutate({ id: environment.id, name }, { onSuccess: onClose });
          }}
        >
          <Label htmlFor="new-name">Name</Label>
          <Input
            id="new-name"
            required
            autoFocus
            maxLength={32}
            value={name}
            onChange={(e) => setName(e.target.value)}
            className="mt-2 font-mono"
          />
          <p className="mt-1 text-xs text-[var(--color-text-muted)]">
            Its domains and namespace stay the same.
          </p>
          {rename.error && <ErrorBanner className="mt-4" message={getErrorMessage(rename.error)} />}
          <div className="mt-6 flex justify-end gap-3">
            <Button type="button" variant="outline" size="sm" onClick={onClose}>
              Cancel
            </Button>
            <Button
              type="submit"
              size="sm"
              disabled={rename.isPending || name === environment.name}
            >
              {rename.isPending ? "Saving…" : "Rename"}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function DeleteDialog({ projectId, environment, onClose }: EnvironmentDialogProps) {
  const deleteEnvironment = useDeleteEnvironment(projectId);
  const [confirmation, setConfirmation] = useState("");
  const { name, resources } = environment;

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <h3 className="font-display text-2xl font-semibold text-[var(--color-text)]">
          Delete environment
        </h3>
        <p className="mt-3 text-base text-[var(--color-text-muted)]">
          This deletes <span className="font-mono font-semibold text-[var(--color-text)]">{name}</span>{" "}
          and everything in it: {resources} resource{resources === 1 ? "" : "s"}, including its
          databases and volumes with their data. This can&apos;t be undone.
        </p>
        {isPreview(environment) && (
          <p className="mt-3 text-base text-[var(--color-text-muted)]">
            A new commit on pull request #{environment.pr} creates it again.
          </p>
        )}
        <form
          className="mt-5"
          onSubmit={(e) => {
            e.preventDefault();
            if (confirmation !== name) return;
            deleteEnvironment.mutate(environment.id, { onSuccess: onClose });
          }}
        >
          <Label htmlFor="confirm-name">
            Type <span className="font-mono">{name}</span> to confirm
          </Label>
          <Input
            id="confirm-name"
            autoFocus
            autoComplete="off"
            value={confirmation}
            onChange={(e) => setConfirmation(e.target.value)}
            className="mt-2 font-mono"
          />
          {deleteEnvironment.error && (
            <ErrorBanner className="mt-4" message={getErrorMessage(deleteEnvironment.error)} />
          )}
          <div className="mt-6 flex justify-end gap-3">
            <Button type="button" variant="outline" size="sm" onClick={onClose}>
              Cancel
            </Button>
            <Button
              type="submit"
              variant="danger"
              size="sm"
              disabled={confirmation !== name || deleteEnvironment.isPending}
            >
              {deleteEnvironment.isPending ? "Deleting…" : "Delete environment"}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

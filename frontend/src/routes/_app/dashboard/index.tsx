import { useState } from "react";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { useDeleteProject, useProjects } from "@/lib/api/projects";
import { getErrorMessage } from "@/lib/api/client";
import { ProjectRow } from "@/components/project-row";
import { DeleteConfirmDialog } from "@/components/delete-confirm-dialog";
import { ErrorBanner } from "@/components/error-banner";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import type { Project } from "@/lib/api/types";
import { pageHead } from "@/lib/site";

export const Route = createFileRoute("/_app/dashboard/")({
  head: pageHead("Projects"),
  component: DashboardIndex,
});

function DashboardIndex() {
  const { data: projects, isLoading, error, refetch } = useProjects();
  const deleteProject = useDeleteProject();
  const navigate = useNavigate();
  const [pendingDelete, setPendingDelete] = useState<Project | null>(null);

  return (
    <main className="mx-auto max-w-4xl px-4 py-10 sm:px-6 lg:px-8">
      <PageHeader title="Projects">
        <Link to="/dashboard/new">
          <Button size="sm">New project</Button>
        </Link>
      </PageHeader>

      {isLoading && (
        <p className="text-base text-[var(--color-text-faint)]">Loading projects…</p>
      )}

      {error && (
        <ErrorBanner
          className="mb-4"
          message={getErrorMessage(error)}
          onRetry={() => refetch()}
          retryLabel="Retry"
        />
      )}

      {projects && projects.length === 0 && (
        <p className="border-y border-[var(--color-border)] py-6 text-[var(--color-text-muted)]">
          No projects yet.{" "}
          <Link to="/dashboard/new" className="text-[var(--color-text)] underline underline-offset-4 hover:text-[var(--color-accent)]">
            Create your first one
          </Link>
        </p>
      )}

      {projects && projects.length > 0 && (
        <ul className="divide-y divide-[var(--color-border)] border-y border-[var(--color-border)]">
          {projects.map((project) => (
            <ProjectRow
              key={project.id}
              name={project.name}
              href={`/projects/${project.id}`}
              onUpdate={() => navigate({ to: "/projects/$projectId/edit", params: { projectId: project.id } })}
              onDelete={() => setPendingDelete(project)}
            />
          ))}
        </ul>
      )}

      <DeleteConfirmDialog
        open={!!pendingDelete}
        onOpenChange={(open) => !open && setPendingDelete(null)}
        resourceName={pendingDelete?.name ?? ""}
        resourceLabel="project"
        pending={deleteProject.isPending}
        error={deleteProject.error ? getErrorMessage(deleteProject.error) : undefined}
        onConfirm={() => {
          if (!pendingDelete) return;
          deleteProject.mutate(pendingDelete.id, {
            onSuccess: () => setPendingDelete(null),
          });
        }}
      />
    </main>
  );
}

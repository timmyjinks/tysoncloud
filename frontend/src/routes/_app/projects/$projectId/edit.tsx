import { useEffect, useState } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useProject, useUpdateProject } from "@/lib/api/projects";
import { getErrorMessage } from "@/lib/api/client";
import { FormShell } from "@/components/form-shell";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { LoadState } from "@/components/page-body";
import { pageHead } from "@/lib/site";

export const Route = createFileRoute("/_app/projects/$projectId/edit")({
  head: pageHead("Rename project"),
  component: EditProjectPage,
});

function EditProjectPage() {
  const { projectId } = Route.useParams();
  const navigate = useNavigate();
  const { data: project, isLoading, error, refetch } = useProject(projectId);
  const updateProject = useUpdateProject(projectId);

  const [name, setName] = useState("");

  useEffect(() => {
    if (!project) return;
    setName(project.name);
  }, [project]);

  if (error || isLoading || !project) {
    return (
      <LoadState
        label="Loading project…"
        error={error ? getErrorMessage(error) : undefined}
        onRetry={() => refetch()}
      />
    );
  }

  return (
    <FormShell
      title="Rename project"
      onSubmit={(e) => {
        e.preventDefault();
        updateProject.mutate(
          { name },
          {
            onSuccess: () =>
              navigate({ to: "/projects/$projectId", params: { projectId } }),
          },
        );
      }}
      error={updateProject.error ? getErrorMessage(updateProject.error) : undefined}
      pending={updateProject.isPending}
      submitLabel="Save changes"
      pendingLabel="Saving…"
      cancelTo="/projects/$projectId"
    >
      <div>
        <Label htmlFor="name">Project name</Label>
        <Input
          id="name"
          required
          value={name}
          onChange={(e) => setName(e.target.value)}
          className="mt-2"
        />
      </div>
    </FormShell>
  );
}

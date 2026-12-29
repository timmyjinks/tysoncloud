import { useState } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { useApplyProjectConfig } from "@/lib/api/project-config";
import { serviceKeys } from "@/lib/api/services";
import { databaseKeys } from "@/lib/api/databases";
import { useCurrentEnvironment } from "@/lib/api/environments";
import { ApiRequestError, getErrorMessage } from "@/lib/api/client";
import { FormShell } from "@/components/form-shell";
import { Textarea } from "@/components/ui/textarea";

export const Route = createFileRoute("/projects/$projectId/config")({
  component: ProjectConfigPage,
});

const EXAMPLE_TOML = `[[services]]
name = "web"
image = "myorg/web:latest"
port = 3000
domain = "shop"

  [services.env]
  LOG_LEVEL = "info"

  [services.volume]
  mount_path = "/data"
  storage_gb = 10

[[services]]
name = "worker"
image = "myorg/worker:latest"
port = 8080
public = false

[[databases]]
name = "primary"
engine = "postgres"
storage_gb = 20

[[databases]]
name = "cache"
engine = "redis"
storage_gb = 5
`;

function ProjectConfigPage() {
  const { projectId } = Route.useParams();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const applyConfig = useApplyProjectConfig(projectId);
  const search = Route.useSearch();
  const { environment } = useCurrentEnvironment(projectId);

  const [content, setContent] = useState("");

  const issues =
    applyConfig.error instanceof ApiRequestError ? applyConfig.error.body?.issues : undefined;

  return (
    <FormShell
      backTo="/projects/$projectId"
      backLabel="Back to project"
      title="Create from config"
      description={`Define services, databases, and volumes as TOML and create them in ${environment?.name ?? "this project"} in one shot. This only creates: if a name is already taken, nothing is changed. To update what exists in production, or to use \${...} references, run tysoncloud config apply with the CLI.`}
      onSubmit={(e) => {
        e.preventDefault();
        applyConfig.mutate(
          { environment_id: search.env, content },
          {
            onSuccess: () => {
              qc.invalidateQueries({ queryKey: serviceKeys.byProject(projectId) });
              qc.invalidateQueries({ queryKey: databaseKeys.byProject(projectId) });
              navigate({ to: "/projects/$projectId", params: { projectId }, search });
            },
          },
        );
      }}
      error={applyConfig.error ? getErrorMessage(applyConfig.error) : undefined}
      errorIssues={issues}
      pending={applyConfig.isPending}
      submitLabel="Create resources"
      pendingLabel="Creating…"
      cancelTo="/projects/$projectId"
    >
      <Textarea
        id="config"
        value={content}
        onChange={(e) => setContent(e.target.value)}
        spellCheck={false}
        rows={24}
        placeholder={EXAMPLE_TOML}
        className="text-sm leading-relaxed font-mono"
      />
    </FormShell>
  );
}
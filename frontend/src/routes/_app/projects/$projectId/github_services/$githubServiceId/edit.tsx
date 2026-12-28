import { useEffect, useState } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useGithubService, useUpdateGithubService } from "@/lib/api/github";
import { getErrorMessage } from "@/lib/api/client";
import { formatEnvLines } from "@/lib/utils";
import { FormShell } from "@/components/form-shell";
import { DomainField } from "@/components/domain-field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { LoadState } from "@/components/page-body";
import { savedSubdomain, toSubdomain } from "@/lib/domain";
import { pageHead } from "@/lib/site";

export const Route = createFileRoute("/_app/projects/$projectId/github_services/$githubServiceId/edit")({
  head: pageHead("Edit GitHub service"),
  component: EditGithubServicePage,
});

function EditGithubServicePage() {
  const { projectId, githubServiceId } = Route.useParams();
  const navigate = useNavigate();
  const { data: service, isLoading, error, refetch } = useGithubService(githubServiceId);
  const updateGithubService = useUpdateGithubService(projectId, githubServiceId);

  const [name, setName] = useState("");
  const [port, setPort] = useState("");
  const [branch, setBranch] = useState("");
  const [isPublic, setIsPublic] = useState(true);
  const [domain, setDomain] = useState("");
  const [env, setEnv] = useState("");

  useEffect(() => {
    if (!service) return;
    setName(service.name);
    setPort(String(service.port));
    setIsPublic(service.public !== false);
    setDomain(savedSubdomain(service.public_domain));
    setEnv(formatEnvLines(service.env ?? {}));
  }, [service]);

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
    <FormShell
      title="Update GitHub service"
      onSubmit={(e) => {
        e.preventDefault();
        const payloadDomain =
          toSubdomain(isPublic ? domain : savedSubdomain(service.public_domain)) ?? null;
        const trimmedBranch = branch.trim();
        updateGithubService.mutate(
          {
            name,
            port: Number(port),
            domain: payloadDomain,
            branch: trimmedBranch || undefined,
            env,
            public: isPublic === (service.public !== false) ? undefined : isPublic,
          },
          {
            onSuccess: () =>
              navigate({
                to: "/projects/$projectId/github_services/$githubServiceId",
                params: { projectId, githubServiceId },
                search: { env: undefined },
              }),
          },
        );
      }}
      error={updateGithubService.error ? getErrorMessage(updateGithubService.error) : undefined}
      pending={updateGithubService.isPending}
      submitLabel="Save changes"
      pendingLabel="Saving…"
      cancelTo="/projects/$projectId/github_services/$githubServiceId"
    >
      <p className="text-sm text-[var(--color-text-muted)]">
        Builds <span className="font-mono text-[var(--color-text)]">{service.repo_name}</span>
        {service.root_dir && service.root_dir !== "." && (
          <>
            {" "}
            in <span className="font-mono text-[var(--color-text)]">{service.root_dir}</span>
          </>
        )}
        , which can't be changed. A new branch rebuilds and redeploys.
      </p>

      <div>
        <Label htmlFor="name">Service name</Label>
        <Input id="name" required value={name} onChange={(e) => setName(e.target.value)} className="mt-2" />
      </div>

      <div>
        <Label htmlFor="branch">Branch</Label>
        <Input
          id="branch"
          value={branch}
          onChange={(e) => setBranch(e.target.value)}
          placeholder={service.branch || "main"}
          className="mt-2 font-mono"
        />
        <p className="mt-1 text-sm text-[var(--color-text-faint)]">
          Pushes to this branch redeploy the service.
        </p>
      </div>

      <div>
        <Label htmlFor="port">Port</Label>
        <Input
          id="port"
          type="number"
          required
          value={port}
          onChange={(e) => setPort(e.target.value)}
          className="mt-2"
        />
      </div>

      <DomainField
        isPublic={isPublic}
        onPublicChange={setIsPublic}
        domain={domain}
        onDomainChange={setDomain}
        hint="Clear it to go back to an automatic domain."
      />

      <div>
        <Label htmlFor="env">Environment variables</Label>
        <Textarea
          id="env"
          value={env}
          onChange={(e) => setEnv(e.target.value)}
          placeholder={"KEY=value\nANOTHER_KEY=value"}
          rows={5}
          className="mt-2"
        />
        <p className="mt-1 text-sm text-[var(--color-text-faint)]">
          One <code>KEY=value</code> per line. Saving replaces the full set.
        </p>
      </div>
    </FormShell>
  );
}

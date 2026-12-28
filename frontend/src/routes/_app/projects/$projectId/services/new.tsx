import { useState } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useCreateService } from "@/lib/api/services";
import { getErrorMessage } from "@/lib/api/client";
import { FormShell } from "@/components/form-shell";
import { DomainField } from "@/components/domain-field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { SERVICE_RESOURCE_LIMITS } from "@/lib/resource-limits";
import { toSubdomain } from "@/lib/domain";
import { pageHead } from "@/lib/site";

export const Route = createFileRoute("/_app/projects/$projectId/services/new")({
  head: pageHead("New service"),
  component: NewServicePage,
});

function NewServicePage() {
  const { projectId } = Route.useParams();
  const navigate = useNavigate();
  const createService = useCreateService(projectId);

  const [name, setName] = useState("");
  const [image, setImage] = useState("");
  const [port, setPort] = useState("3000");
  const [isPublic, setIsPublic] = useState(true);
  const [domain, setDomain] = useState("");
  const [env, setEnv] = useState("");

  return (
    <FormShell
      title="New service"
      onSubmit={(e) => {
        e.preventDefault();
        const payloadDomain = isPublic ? toSubdomain(domain) : undefined;
        createService.mutate(
          { name, image, port: Number(port), domain: payloadDomain, public: isPublic, env },
          { onSuccess: () => navigate({ to: "/projects/$projectId", params: { projectId } }) },
        );
      }}
      error={createService.error ? getErrorMessage(createService.error) : undefined}
      pending={createService.isPending}
      submitLabel="Deploy service"
      pendingLabel="Deploying…"
      cancelTo="/projects/$projectId"
    >
      <div>
        <Label htmlFor="name">Service name</Label>
        <Input
          id="name"
          required
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="web"
          className="mt-2"
        />
      </div>

      <div>
        <Label htmlFor="image">Docker image</Label>
        <Input
          id="image"
          required
          value={image}
          onChange={(e) => setImage(e.target.value)}
          placeholder="nginx:latest"
          className="mt-2 font-mono"
        />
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
        hint="Optional. Leave it empty for an automatic domain."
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
          Optional. One <code>KEY=value</code> per line.
        </p>
      </div>

      <p className="text-sm text-[var(--color-text-faint)]">
        Each instance gets up to {SERVICE_RESOURCE_LIMITS.cpu} and {SERVICE_RESOURCE_LIMITS.memory} of
        memory.
      </p>
    </FormShell>
  );
}

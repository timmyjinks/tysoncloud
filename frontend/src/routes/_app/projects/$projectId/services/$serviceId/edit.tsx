import { useEffect, useState } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useService, useUpdateService } from "@/lib/api/services";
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

export const Route = createFileRoute("/_app/projects/$projectId/services/$serviceId/edit")({
  head: pageHead("Edit service"),
  component: EditServicePage,
});

function EditServicePage() {
  const { projectId, serviceId } = Route.useParams();
  const navigate = useNavigate();
  const { data: service, isLoading, error, refetch } = useService(serviceId);
  const updateService = useUpdateService(projectId, serviceId);

  const [name, setName] = useState("");
  const [image, setImage] = useState("");
  const [port, setPort] = useState("");
  const [isPublic, setIsPublic] = useState(true);
  const [domain, setDomain] = useState("");
  const [env, setEnv] = useState("");

  useEffect(() => {
    if (!service) return;
    setName(service.name);
    setImage(service.image);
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
      title="Update service"
      onSubmit={(e) => {
        e.preventDefault();
        const payloadDomain =
          toSubdomain(isPublic ? domain : savedSubdomain(service.public_domain)) ?? null;
        updateService.mutate(
          {
            name,
            image,
            port: Number(port),
            domain: payloadDomain,
            env,
            public: isPublic === (service.public !== false) ? undefined : isPublic,
          },
          {
            onSuccess: () =>
              navigate({
                to: "/projects/$projectId/services/$serviceId",
                params: { projectId, serviceId },
                search: { env: undefined },
              }),
          },
        );
      }}
      error={updateService.error ? getErrorMessage(updateService.error) : undefined}
      pending={updateService.isPending}
      submitLabel="Save changes"
      pendingLabel="Saving…"
      cancelTo="/projects/$projectId/services/$serviceId"
    >
      <div>
        <Label htmlFor="name">Service name</Label>
        <Input
          id="name"
          required
          value={name}
          onChange={(e) => setName(e.target.value)}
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

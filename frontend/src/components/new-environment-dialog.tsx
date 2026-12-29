import { useState } from "react";
import { isPreview, useCreateEnvironment, useEnvironments } from "@/lib/api/environments";
import { useGithubServices } from "@/lib/api/github";
import { getErrorMessage } from "@/lib/api/client";
import type { Environment } from "@/lib/api/types";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/select";
import { ErrorBanner } from "@/components/error-banner";

type NewEnvironmentDialogProps = {
  projectId: string;
  onClose: () => void;
  onCreated: (environment: Environment) => void;
};

/** Render it only while it's open, so that it starts empty each time. */
export function NewEnvironmentDialog({ projectId, onClose, onCreated }: NewEnvironmentDialogProps) {
  const { data: environments } = useEnvironments(projectId);
  const createEnvironment = useCreateEnvironment(projectId);
  const [name, setName] = useState("");
  const [copyFrom, setCopyFrom] = useState("");
  const [branches, setBranches] = useState<Record<string, string>>({});

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[90vh] overflow-y-auto">
        <h3 className="font-display text-2xl font-semibold text-[var(--color-text)]">
          New environment
        </h3>
        <p className="mt-2 text-base text-[var(--color-text-muted)]">
          A separate set of services and databases in this project, such as staging.
        </p>

        <form
          className="mt-6 space-y-5"
          onSubmit={(e) => {
            e.preventDefault();
            createEnvironment.mutate(
              copyFrom ? { name, copy_from: copyFrom, branches } : { name },
              { onSuccess: onCreated },
            );
          }}
        >
          <div>
            <Label htmlFor="environment-name">Name</Label>
            <Input
              id="environment-name"
              required
              autoFocus
              maxLength={32}
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="staging"
              className="mt-2 font-mono"
            />
            <p className="mt-1 text-xs text-[var(--color-text-muted)]">
              Lowercase letters, numbers and hyphens.
            </p>
          </div>

          <div>
            <Label htmlFor="copy-from">Start with</Label>
            <Select
              id="copy-from"
              value={copyFrom}
              onChange={(e) => {
                setCopyFrom(e.target.value);
                setBranches({});
              }}
              className="mt-2"
            >
              <option value="">Nothing</option>
              {(environments ?? [])
                .filter((e) => !isPreview(e))
                .map((e) => (
                  <option key={e.id} value={e.id}>
                    A copy of {e.name}
                  </option>
                ))}
            </Select>
          </div>

          {copyFrom && (
            <>
              <BranchFields
                projectId={projectId}
                environmentId={copyFrom}
                branches={branches}
                onChange={setBranches}
              />
              <div className="space-y-2 rounded-md bg-[var(--color-surface-2)] p-3 text-sm text-[var(--color-text-muted)]">
                <p>Databases and volumes start empty. No data is copied.</p>
                <p>
                  Variables that point to a copied service or database are changed to point to the
                  new one. Everything else, such as API keys, is copied as it is, so check for keys
                  that this environment shouldn&apos;t share.
                </p>
              </div>
            </>
          )}

          {createEnvironment.error && (
            <ErrorBanner message={getErrorMessage(createEnvironment.error)} />
          )}

          <div className="flex justify-end gap-3">
            <Button type="button" variant="outline" size="sm" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" size="sm" disabled={createEnvironment.isPending}>
              {createEnvironment.isPending ? "Creating…" : "Create environment"}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

type BranchFieldsProps = {
  projectId: string;
  environmentId: string;
  branches: Record<string, string>;
  onChange: (branches: Record<string, string>) => void;
};

function BranchFields({ projectId, environmentId, branches, onChange }: BranchFieldsProps) {
  const { data: services, error } = useGithubServices(projectId, environmentId);
  if (error) return <ErrorBanner message={getErrorMessage(error)} />;
  if (!services?.length) return null;

  return (
    <fieldset>
      <legend className="text-base font-medium text-[var(--color-text)]">Branches</legend>
      <p className="mt-1 text-xs text-[var(--color-text-muted)]">
        Each push to a branch deploys here. Leave one empty to use the same branch.
      </p>
      <div className="mt-3 space-y-3">
        {services.map((service) => (
          <div key={service.id} className="flex items-center gap-3">
            <Label
              htmlFor={`branch-${service.id}`}
              title={service.repo_name}
              className="w-36 shrink-0 truncate font-mono"
            >
              {service.name}
            </Label>
            <Input
              id={`branch-${service.id}`}
              value={branches[service.id] ?? ""}
              onChange={(e) => onChange({ ...branches, [service.id]: e.target.value })}
              placeholder={service.branch || "main"}
              className="font-mono"
            />
          </div>
        ))}
      </div>
    </fieldset>
  );
}

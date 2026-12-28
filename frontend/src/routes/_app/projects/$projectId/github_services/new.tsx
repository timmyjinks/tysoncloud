import { useMemo, useState } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { Check } from "lucide-react";
import { useCreateGithubService, useGithubApp, useGithubConnections, useGithubRepos } from "@/lib/api/github";
import { getErrorMessage } from "@/lib/api/client";
import { FormShell } from "@/components/form-shell";
import { DomainField } from "@/components/domain-field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { ErrorBanner } from "@/components/error-banner";
import { SERVICE_RESOURCE_LIMITS } from "@/lib/resource-limits";
import { toSubdomain } from "@/lib/domain";
import { cn } from "@/lib/utils";
import { pageHead } from "@/lib/site";

export const Route = createFileRoute("/_app/projects/$projectId/github_services/new")({
  head: pageHead("New GitHub service"),
  component: NewGithubServicePage,
});

function NewGithubServicePage() {
  const { projectId } = Route.useParams();
  const navigate = useNavigate();
  const createGithubService = useCreateGithubService(projectId);
  const { data: connections } = useGithubConnections();
  const { data: appInfo } = useGithubApp();
  const installationId = connections?.[0]?.installation_id ? String(connections[0].installation_id) : "";
  const {
    data: reposData,
    isLoading: reposLoading,
    isFetching: reposFetching,
    error: reposError,
    refetch: refetchRepos,
  } = useGithubRepos(installationId);

  const [name, setName] = useState("");
  const [repo, setRepo] = useState("");
  const [repoId, setRepoId] = useState("");
  const [port, setPort] = useState("3000");
  const [rootDir, setRootDir] = useState("");
  const [branch, setBranch] = useState("");
  const [isPublic, setIsPublic] = useState(true);
  const [domain, setDomain] = useState("");
  const [env, setEnv] = useState("");
  const [filter, setFilter] = useState("");
  const [repoError, setRepoError] = useState<string | null>(null);

  const repos = useMemo(() => reposData?.repositories ?? [], [reposData]);

  const filteredRepos = useMemo(() => {
    if (!filter) return repos;
    const q = filter.toLowerCase();
    return repos.filter((r) => r.full_name.toLowerCase().includes(q));
  }, [repos, filter]);

  const hasConnection = !!installationId;

  // Settings edit flow has no redirect back to us, so link out to GitHub and
  // let the user return here and hit Refresh (plus auto-refetch on focus).
  // Native anchors (not window.open): real link clicks open a new tab per the
  // browser's tab preference and are never treated as popups.
  const configureUrl = useMemo(() => {
    if (installationId) return `https://github.com/settings/installations/${installationId}`;
    if (appInfo?.install_url) return appInfo.install_url;
    return "https://github.com/settings/installations";
  }, [appInfo, installationId]);

  return (
    <FormShell
      title="New GitHub service"
      onSubmit={(e) => {
        e.preventDefault();
        if (!repo || !repoId) {
          setRepoError("Please select a repository from the list.");
          return;
        }
        setRepoError(null);
        const payloadDomain = isPublic ? toSubdomain(domain) : undefined;
        createGithubService.mutate(
          {
            name,
            repo,
            repo_id: Number(repoId),
            port: Number(port),
            domain: payloadDomain,
            public: isPublic,
            root_dir: rootDir.trim() || ".",
            branch: branch.trim() || "main",
            env,
          },
          { onSuccess: () => navigate({ to: "/projects/$projectId", params: { projectId } }) },
        );
      }}
      error={createGithubService.error ? getErrorMessage(createGithubService.error) : undefined}
      pending={createGithubService.isPending}
      submitLabel="Deploy from GitHub"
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
        <Label htmlFor="repo-filter">Repository</Label>
        {!hasConnection ? (
          <p className="mt-2 text-sm text-[var(--color-text-muted)]">
            Connect GitHub from the top bar to choose a repository.
          </p>
        ) : reposLoading ? (
          <p className="mt-2 text-sm text-[var(--color-text-faint)]">Loading repositories…</p>
        ) : reposError ? (
          <ErrorBanner className="mt-2" message={getErrorMessage(reposError)} />
        ) : (
          repos.length > 0 && (
            <>
              <Input
                id="repo-filter"
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
                placeholder="Search repositories"
                className="mt-2"
              />
              <div className="mt-2 max-h-64 divide-y divide-[var(--color-border)] overflow-y-auto border-y border-[var(--color-border)]">
                {filteredRepos.map((r) => {
                  const selected = repo === r.full_name;
                  return (
                    <button
                      key={r.id}
                      type="button"
                      aria-pressed={selected}
                      onClick={() => {
                        setRepo(r.full_name);
                        setRepoId(String(r.id));
                        setRepoError(null);
                      }}
                      className={cn(
                        "flex w-full cursor-pointer items-center justify-between gap-3 py-2 text-left text-sm hover:text-[var(--color-text)]",
                        selected
                          ? "font-medium text-[var(--color-text)]"
                          : "text-[var(--color-text-muted)]",
                      )}
                    >
                      <span className="flex min-w-0 items-center gap-2">
                        <Check className={cn("h-4 w-4 shrink-0", !selected && "invisible")} />
                        <span className="truncate font-mono">{r.full_name}</span>
                      </span>
                      <span className="shrink-0 pr-3 text-[var(--color-text-faint)]">
                        {r.private ? "private" : "public"}
                      </span>
                    </button>
                  );
                })}
                {filteredRepos.length === 0 && (
                  <p className="py-2 text-sm text-[var(--color-text-faint)]">No matches.</p>
                )}
              </div>
            </>
          )
        )}
        {repoError && <p className="mt-2 text-sm text-[var(--color-bad)]">{repoError}</p>}
        {hasConnection && !reposLoading && (
          <p className="mt-2 text-sm text-[var(--color-text-faint)]">
            {repo ? (
              <>
                Selected <span className="font-mono text-[var(--color-text)]">{repo}</span>.{" "}
              </>
            ) : (
              repos.length === 0 && !reposError && "No repositories found. "
            )}
            Missing one?{" "}
            <a
              href={configureUrl}
              target="_blank"
              rel="noreferrer"
              className="underline underline-offset-4 hover:text-[var(--color-accent)]"
            >
              Give access on GitHub
            </a>
            , then{" "}
            <button
              type="button"
              onClick={() => refetchRepos()}
              disabled={reposFetching}
              className="cursor-pointer underline underline-offset-4 hover:text-[var(--color-accent)] disabled:cursor-default"
            >
              {reposFetching ? "refreshing…" : "refresh"}
            </button>
            .
          </p>
        )}
      </div>

      <div>
        <Label htmlFor="root_dir">Root directory</Label>
        <Input
          id="root_dir"
          value={rootDir}
          onChange={(e) => setRootDir(e.target.value)}
          placeholder="."
          className="mt-2 font-mono"
        />
        <p className="mt-1 text-sm text-[var(--color-text-faint)]">
          Optional. A subdirectory such as <code className="font-mono">apps/web</code>.
        </p>
      </div>

      <div>
        <Label htmlFor="branch">Branch</Label>
        <Input
          id="branch"
          value={branch}
          onChange={(e) => setBranch(e.target.value)}
          placeholder="main"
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

import { useMemo, useState } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { ExternalLink, Github, Lock, RefreshCw, Search, X } from "lucide-react";
import { useCreateGithubService, useGithubApp, useGithubConnections, useGithubRepos } from "@/lib/api/github";
import { useCurrentEnvironment } from "@/lib/api/environments";
import { getErrorMessage } from "@/lib/api/client";
import { FormShell } from "@/components/form-shell";
import { PublicDomainField } from "@/components/public-domain-field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { ErrorBanner } from "@/components/error-banner";
import { SERVICE_RESOURCE_LIMITS } from "@/lib/resource-limits";

export const Route = createFileRoute("/projects/$projectId/github_services/new")({
  component: NewGithubServicePage,
});

function NewGithubServicePage() {
  const { projectId } = Route.useParams();
  const navigate = useNavigate();
  const createGithubService = useCreateGithubService(projectId);
  const search = Route.useSearch();
  const { environment } = useCurrentEnvironment(projectId);
  const target = environment?.name ?? "this project";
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
      backTo="/projects/$projectId"
      backLabel="Back to project"
      title="New GitHub service"
      description={`Build a GitHub repository and deploy it to ${target}.`}
      onSubmit={(e) => {
        e.preventDefault();
        if (!repo || !repoId) {
          setRepoError("Please select a repository from the list.");
          return;
        }
        setRepoError(null);
        const trimmed = domain.trim();
        const toPayload = (raw: string): string | undefined => {
          let v = raw.trim();
          if (!v) return undefined;
          if (v.startsWith("tc-")) v = v.slice(3);
          if (v.includes(".")) v = v.split(".")[0]!;
          return v;
        };
        const payloadDomain = isPublic ? toPayload(trimmed) : undefined;
        createGithubService.mutate(
          {
            environment_id: search.env,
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
          { onSuccess: () => navigate({ to: "/projects/$projectId", params: { projectId }, search }) },
        );
      }}
      error={createGithubService.error ? getErrorMessage(createGithubService.error) : undefined}
      pending={createGithubService.isPending}
      submitLabel="Deploy from GitHub"
      pendingLabel="Deploying…"
      cancelTo="/projects/$projectId"
    >
      {!hasConnection && <ErrorBanner message="No GitHub connection found. Connect GitHub from the sidebar Integrations section." />}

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
        <div className="flex items-center justify-between gap-2">
          <Label htmlFor="repo-filter">Repository</Label>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => refetchRepos()}
              disabled={reposLoading || reposFetching || !hasConnection}
              className="inline-flex cursor-pointer items-center gap-1 rounded p-1 text-xs text-[var(--color-text-faint)] hover:text-[var(--color-text)] disabled:cursor-default disabled:opacity-50"
              title="Refresh repository list"
              aria-label="Refresh repository list"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${reposFetching ? "animate-spin" : ""}`} />
              Refresh
            </button>
            <a
              href={configureUrl}
              target="_blank"
              rel="noreferrer"
              className="inline-flex cursor-pointer items-center gap-1 rounded p-1 text-xs text-[var(--color-text-faint)] hover:text-[var(--color-accent)]"
              title="Add or remove repository access in GitHub (opens in a new tab)"
            >
              <ExternalLink className="h-3.5 w-3.5" />
              Configure GitHub App
            </a>
          </div>
        </div>
        <p className="mt-1 text-xs text-[var(--color-text-faint)]">
          Opens GitHub in a new tab — Save there, come back here, and hit Refresh.
        </p>
        {reposLoading ? (
          <p className="mt-2 text-sm text-[var(--color-text-faint)]">loading repositories…</p>
        ) : reposError ? (
          <>
            <ErrorBanner className="mt-2" message={getErrorMessage(reposError)} />
            <p className="mt-2 text-xs text-[var(--color-text-muted)]">
              Missing a repo?{" "}
              <a href={configureUrl} target="_blank" rel="noreferrer" className="cursor-pointer underline hover:text-[var(--color-accent)]">
                Configure the GitHub App
              </a>{" "}
              to grant access, then hit Refresh.
            </p>
          </>
        ) : repos.length === 0 ? (
          <p className="mt-2 text-sm text-[var(--color-text-faint)]">
            No repositories found.{" "}
            <a href={configureUrl} target="_blank" rel="noreferrer" className="cursor-pointer underline hover:text-[var(--color-accent)]">
              Configure the GitHub App
            </a>{" "}
            to grant access, then hit Refresh.
          </p>
        ) : (
          <>
            <div className="relative mt-2">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-[var(--color-text-faint)]" />
              <Input
                id="repo-filter"
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
                placeholder="Search repositories…"
                className="pl-9"
              />
            </div>

            {repo && (
              <div className="mt-3 flex items-center justify-between rounded-md border border-[var(--color-accent)] bg-[var(--color-accent-soft)] px-3 py-2">
                <span className="flex items-center gap-2 text-sm">
                  <Github className="h-4 w-4 shrink-0 text-[var(--color-accent)]" />
                  <span className="font-mono font-medium text-[var(--color-accent)]">{repo}</span>
                </span>
                <button
                  type="button"
                  onClick={() => {
                    setRepo("");
                    setRepoId("");
                  }}
                  className="cursor-pointer rounded p-1 text-[var(--color-accent)] hover:bg-black/5"
                  aria-label="Clear selected repository"
                >
                  <X className="h-4 w-4" />
                </button>
              </div>
            )}

            <div className="mt-2 overflow-hidden rounded-md border border-[var(--color-border)] bg-[var(--color-surface)]">
              <div className="max-h-64 overflow-y-auto divide-y divide-[var(--color-border)]">
                {filteredRepos.length === 0 ? (
                  <p className="px-3 py-8 text-center text-sm text-[var(--color-text-faint)]">
                    No matches.{" "}
                    <a href={configureUrl} target="_blank" rel="noreferrer" className="cursor-pointer underline hover:text-[var(--color-accent)]">
                      Configure the GitHub App
                    </a>{" "}
                    if the repo was just added.
                  </p>
                ) : (
                  filteredRepos.map((r) => {
                    const selected = repo === r.full_name;
                    return (
                      <button
                        key={r.id}
                        type="button"
                        onClick={() => {
                          setRepo(r.full_name);
                          setRepoId(String(r.id));
                          setRepoError(null);
                        }}
                        className={`flex w-full items-center justify-between px-3 py-2 text-left text-sm transition-colors hover:bg-[var(--color-surface-2)] ${selected ? "bg-[var(--color-accent-soft)] text-[var(--color-accent)]" : "text-[var(--color-text)]"}`}
                      >
                        <span className="truncate font-mono">{r.full_name}</span>
                        <span className="ml-2 inline-flex shrink-0 items-center gap-1 text-xs text-[var(--color-text-faint)]">
                          {r.private && <Lock className="h-3 w-3" />}
                          {r.private ? "private" : "public"}
                        </span>
                      </button>
                    );
                  })
                )}
              </div>
              <div className="border-t border-[var(--color-border)] bg-[var(--color-surface-2)] px-3 py-2 text-xs text-[var(--color-text-faint)]">
                {filteredRepos.length} of {repos.length} repositories
                {repo ? " · selected" : ""}
              </div>
            </div>
          </>
        )}
        {repoError && <p className="mt-2 text-xs text-red-500">{repoError}</p>}
        {!repo && !reposLoading && !reposError && repos.length > 0 && (
          <p className="mt-2 text-xs text-[var(--color-text-muted)]">Select a repository from the list above.</p>
        )}
      </div>

      <div>
        <Label htmlFor="root_dir">Root directory</Label>
        <Input
          id="root_dir"
          value={rootDir}
          onChange={(e) => setRootDir(e.target.value)}
          placeholder="/ (repository root)"
          className="mt-2 font-mono"
        />
        <p className="mt-1 text-xs text-[var(--color-text-muted)]">
          Leave empty for the repository root, or enter a subdirectory (e.g.{" "}
          <code className="font-mono">apps/web</code>).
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
        <p className="mt-1 text-xs text-[var(--color-text-muted)]">
          Branch to build and deploy from. Pushes to this branch will auto-redeploy.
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
          className="mt-2 font-mono"
        />
      </div>

      <PublicDomainField checked={isPublic} onChange={setIsPublic} />

      <div hidden={!isPublic}>
        <Label htmlFor="domain">Custom domain</Label>
        {domain.trim().includes(".") ? (
          <Input
            id="domain"
            value={domain}
            onChange={(e) => setDomain(e.target.value)}
            placeholder="my-app.example.com"
            className="mt-2 font-mono"
            aria-describedby="domain-help domain-preview"
          />
        ) : (
          <div className="mt-2 flex items-center">
            <span className="rounded-l-md border border-r-0 border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-sm font-mono text-[var(--color-text-muted)]">
              tc-
            </span>
            <Input
              id="domain"
              value={domain}
              onChange={(e) => setDomain(e.target.value)}
              placeholder="my-app"
              className="rounded-none font-mono"
              aria-describedby="domain-help domain-preview"
            />
            <span className="rounded-r-md border border-l-0 border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-sm font-mono text-[var(--color-text-muted)]">
              .tysonjenkins.dev
            </span>
          </div>
        )}
        <p id="domain-help" className="mt-1 text-xs text-[var(--color-text-muted)]">
          Optional. Leave blank for an auto-generated domain.
        </p>
        <p id="domain-preview" className="mt-1 text-xs text-[var(--color-text-faint)]">
          Preview:{" "}
          <code className="font-mono">
            https://
            {(() => {
              let v = domain.trim();
              if (!v) return "tc-my-app.tysonjenkins.dev";
              if (v.startsWith("tc-")) v = v.slice(3);
              if (v.includes(".")) v = v.split(".")[0]!;
              return `tc-${v}.tysonjenkins.dev`;
            })()}
          </code>
        </p>
      </div>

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
        <p className="mt-1 text-xs text-[var(--color-text-muted)]">
          One <code>KEY=value</code> pair per line. Optional.
        </p>
      </div>

      <p className="text-xs text-[var(--color-text-muted)]">
        Each instance gets up to <code className="font-mono">{SERVICE_RESOURCE_LIMITS.cpu}</code> and{" "}
        <code className="font-mono">{SERVICE_RESOURCE_LIMITS.memory}</code> of memory. Pushes to the branch will auto-redeploy.
      </p>


    </FormShell>
  );
}

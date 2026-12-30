import { useState } from "react";
import { Github } from "lucide-react";
import { useDeleteGithubConnection, useGithubConnections } from "@/lib/api/github";
import { getErrorMessage } from "@/lib/api/client";
import { useGithubInstall } from "@/lib/use-github-install";
import { ErrorBanner } from "@/components/error-banner";
import { Button } from "@/components/ui/button";

export function IntegrationsSettings() {
  const { data: connections, isLoading, error, refetch } = useGithubConnections();
  const disconnect = useDeleteGithubConnection();
  const { connect, canConnect, isConnecting, connectError } = useGithubInstall("dashboard");
  const [confirming, setConfirming] = useState(false);
  const connection = connections?.[0];

  return (
    <section>
      <h1 className="border-b border-[var(--color-border)] pb-4 text-lg font-semibold text-[var(--color-text)]">
        Integrations
      </h1>

      <h2 className="mt-6 flex items-center gap-2 text-sm font-semibold text-[var(--color-text)]">
        <Github className="h-4 w-4" />
        GitHub
      </h2>

      {isLoading && (
        <p className="mt-4 text-sm text-[var(--color-text-faint)]">loading connection…</p>
      )}

      {error && (
        <ErrorBanner className="mt-4" message={getErrorMessage(error)} onRetry={() => refetch()} />
      )}

      {connections && !connection && (
        <div className="mt-4">
          <p className="text-sm text-[var(--color-text-muted)]">
            Install the GitHub App to build and deploy your repositories on every push.
          </p>
          <Button className="mt-4" size="sm" onClick={connect} disabled={!canConnect || isConnecting}>
            {isConnecting ? "Connecting…" : "Connect GitHub"}
          </Button>
          {connectError && (
            <ErrorBanner className="mt-4" message={getErrorMessage(connectError)} />
          )}
        </div>
      )}

      {connection && (
        <div className="mt-4">
          <dl className="space-y-2 text-sm">
            <div className="flex justify-between gap-4">
              <dt className="text-[var(--color-text-muted)]">Installation ID</dt>
              <dd className="font-mono text-[var(--color-text)]">{connection.installation_id}</dd>
            </div>
            <div className="flex justify-between gap-4">
              <dt className="text-[var(--color-text-muted)]">Connected</dt>
              <dd className="font-mono text-[var(--color-text)]">
                {new Date(connection.created_at).toLocaleDateString()}
              </dd>
            </div>
          </dl>

          {confirming ? (
            <div className="mt-6 rounded-md border border-[var(--color-border-strong)] p-4">
              <p className="text-sm text-[var(--color-text-muted)]">
                Disconnect GitHub? Running services stay up, but pushes stop deploying until you
                reconnect. The app stays installed on GitHub until you uninstall it there.
              </p>
              {disconnect.error && (
                <ErrorBanner className="mt-4" message={getErrorMessage(disconnect.error)} />
              )}
              <div className="mt-4 flex justify-end gap-3">
                <Button variant="outline" size="sm" onClick={() => setConfirming(false)}>
                  Cancel
                </Button>
                <Button
                  variant="danger"
                  size="sm"
                  disabled={disconnect.isPending}
                  onClick={() =>
                    disconnect.mutate(connection.id, { onSuccess: () => setConfirming(false) })
                  }
                >
                  {disconnect.isPending ? "Disconnecting…" : "Disconnect"}
                </Button>
              </div>
            </div>
          ) : (
            <div className="mt-6 flex items-center justify-between gap-4">
              <a
                href={`https://github.com/settings/installations/${connection.installation_id}`}
                target="_blank"
                rel="noreferrer"
                className="text-sm text-[var(--color-text-muted)] underline hover:text-[var(--color-accent)]"
              >
                Manage on GitHub
              </a>
              <Button
                variant="danger"
                size="sm"
                onClick={() => {
                  disconnect.reset();
                  setConfirming(true);
                }}
              >
                Disconnect
              </Button>
            </div>
          )}
        </div>
      )}
    </section>
  );
}

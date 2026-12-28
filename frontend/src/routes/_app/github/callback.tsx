import { useEffect } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useAuth } from "@clerk/clerk-react";
import { useCreateGithubConnection, useGithubApp } from "@/lib/api/github";
import { getErrorMessage } from "@/lib/api/client";
import { ErrorBanner } from "@/components/error-banner";
import { Button } from "@/components/ui/button";
import { pageHead } from "@/lib/site";

export const Route = createFileRoute("/_app/github/callback")({
  validateSearch: (search: Record<string, unknown>) => ({
    // TanStack's default search parser JSON-parses values, so installation_id
    // arrives as a number. Keep it one: returning a string makes the router
    // re-serialize it as installation_id=%22123%22 and rewrite the URL.
    installation_id:
      typeof search.installation_id === "number"
        ? search.installation_id
        : typeof search.installation_id === "string" && /^\d+$/.test(search.installation_id)
          ? Number(search.installation_id)
          : undefined,
    setup_action: typeof search.setup_action === "string" ? search.setup_action : undefined,
    state: typeof search.state === "string" ? search.state : undefined,
    code: typeof search.code === "string" ? search.code : undefined,
  }),
  head: pageHead("Connect GitHub"),
  component: GithubCallbackPage,
});

function GithubCallbackPage() {
  const navigate = useNavigate();
  const { installation_id, state, code } = Route.useSearch();
  const createConnection = useCreateGithubConnection();
  const { data: githubApp } = useGithubApp();

  // GitHub's authorization `code` is single-use, so a failed connection can't
  // be retried with it; send the user back through the install flow instead.
  const restartInstall = () => {
    const installUrl = githubApp?.install_url;
    if (!installUrl) return;
    window.location.href = state
      ? `${installUrl}${installUrl.includes("?") ? "&" : "?"}state=${encodeURIComponent(state)}`
      : installUrl;
  };
  const { isLoaded, isSignedIn } = useAuth();

  const hasOpener = () => {
    try {
      return !!window.opener && !window.opener.closed;
    } catch {
      return false;
    }
  };

  const isPopup = () => {
    try {
      return hasOpener() || window.name === "tysoncloud-github-install";
    } catch {
      return hasOpener();
    }
  };

  const forceClose = () => {
    try {
      window.close();
    } catch {}
    try {
      window.self.close();
    } catch {}
    try {
      window.top?.close();
    } catch {}
  };

  const notifyOpener = (installationId: number) => {
    try {
      if (hasOpener()) {
        window.opener.postMessage(
          { type: "github-app-installed", installation_id: installationId, state, code },
          window.location.origin,
        );
        return true;
      }
    } catch {}
    return false;
  };

  useEffect(() => {
    if (!installation_id) return;
    if (hasOpener()) {
      notifyOpener(installation_id);
      forceClose();
    }
  }, [installation_id, state, code]);

  useEffect(() => {
    if (hasOpener()) return;
    if (!isLoaded || !isSignedIn || !installation_id) return;
    if (createConnection.isSuccess || createConnection.isPending || createConnection.isError) return;
    createConnection.mutate(
      { installation_id: Number(installation_id), code: code ?? "" },
      {
        onSuccess: () => {
          if (isPopup()) {
            forceClose();
            setTimeout(() => forceClose(), 200);
            return;
          }
          const projectId = state;
          if (projectId) {
            navigate({
              to: "/projects/$projectId",
              params: { projectId },
              search: {} as never,
            });
          } else {
            navigate({ to: "/dashboard" });
          }
        },
      },
    );
  }, [isLoaded, isSignedIn, installation_id, state, code, createConnection, navigate]);

  if (!installation_id) {
    return (
      <main className="mx-auto max-w-xl px-4 py-16 text-center">
        <h1 className="font-display text-2xl font-semibold text-[var(--color-text)]">GitHub callback</h1>
        <p className="mt-2 text-sm text-[var(--color-text-muted)]">
          No installation ID was provided. Try installing the app again from the project page.
        </p>
        <Button className="mt-6" onClick={() => navigate({ to: "/dashboard" })}>
          Back to dashboard
        </Button>
      </main>
    );
  }

  if (hasOpener()) {
    return (
      <main className="mx-auto max-w-xl px-4 py-16 text-center">
        <h1 className="font-display text-2xl font-semibold text-[var(--color-text)]">Connecting GitHub…</h1>
        <p className="mt-2 text-sm text-[var(--color-text-muted)]">Installation ID: {installation_id}</p>
        <p className="mt-4 text-sm text-[var(--color-text-faint)]">Finishing in parent window…</p>
        <p className="mt-2 text-sm text-[var(--color-text-faint)]">If this window does not close, click below.</p>
        <Button
          className="mt-6"
          onClick={() => {
            notifyOpener(installation_id!);
            forceClose();
          }}
        >
          Close window
        </Button>
      </main>
    );
  }

  if (isPopup()) {
    if (!isLoaded) {
      return (
        <main className="mx-auto max-w-xl px-4 py-16 text-center">
          <h1 className="font-display text-2xl font-semibold text-[var(--color-text)]">Connecting GitHub…</h1>
          <p className="mt-2 text-sm text-[var(--color-text-muted)]">Installation ID: {installation_id}</p>
          <p className="mt-4 text-sm text-[var(--color-text-faint)]">Loading…</p>
          <Button className="mt-6" onClick={() => forceClose()}>
            Close window
          </Button>
        </main>
      );
    }
    if (!isSignedIn) {
      return (
        <main className="mx-auto max-w-xl px-4 py-16 text-center">
          <h1 className="font-display text-2xl font-semibold text-[var(--color-text)]">Sign in required</h1>
          <p className="mt-2 text-sm text-[var(--color-text-muted)]">Please sign in to complete the GitHub connection.</p>
          <Button className="mt-6" onClick={() => navigate({ to: "/sign-in" })}>
            Sign in
          </Button>
        </main>
      );
    }
    return (
      <main className="mx-auto max-w-xl px-4 py-16 text-center">
        <h1 className="font-display text-2xl font-semibold text-[var(--color-text)]">Connecting GitHub…</h1>
        <p className="mt-2 text-sm text-[var(--color-text-muted)]">Installation ID: {installation_id}</p>
        {createConnection.isPending && <p className="mt-4 text-sm text-[var(--color-text-faint)]">Saving connection…</p>}
        {createConnection.isSuccess && <p className="mt-4 text-sm text-[var(--color-text-faint)]">Connected. Closing…</p>}
        {createConnection.isSuccess && (
          <Button className="mt-6" onClick={() => forceClose()}>
            Close window
          </Button>
        )}
        {createConnection.isError && (
          <ErrorBanner className="mt-6" message={getErrorMessage(createConnection.error)} />
        )}
        {createConnection.isError && (
          <div className="mt-4 flex justify-center gap-2">
            <Button onClick={restartInstall} disabled={!githubApp?.install_url}>Try again</Button>
            <Button variant="outline" onClick={() => forceClose()}>
              Close window
            </Button>
          </div>
        )}
      </main>
    );
  }

  if (!isLoaded) {
    return (
      <main className="mx-auto max-w-xl px-4 py-16 text-center">
        <h1 className="font-display text-2xl font-semibold text-[var(--color-text)]">Connecting GitHub…</h1>
        <p className="mt-2 text-sm text-[var(--color-text-muted)]">Installation ID: {installation_id}</p>
        <p className="mt-4 text-sm text-[var(--color-text-faint)]">Loading…</p>
      </main>
    );
  }

  if (!isSignedIn) {
    return (
      <main className="mx-auto max-w-xl px-4 py-16 text-center">
        <h1 className="font-display text-2xl font-semibold text-[var(--color-text)]">Sign in required</h1>
        <p className="mt-2 text-sm text-[var(--color-text-muted)]">Please sign in to complete the GitHub connection.</p>
        <Button className="mt-6" onClick={() => navigate({ to: "/sign-in" })}>
          Sign in
        </Button>
      </main>
    );
  }

  return (
    <main className="mx-auto max-w-xl px-4 py-16 text-center">
      <h1 className="font-display text-2xl font-semibold text-[var(--color-text)]">Connecting GitHub…</h1>
      <p className="mt-2 text-sm text-[var(--color-text-muted)]">Installation ID: {installation_id}</p>
      {createConnection.isPending && <p className="mt-4 text-sm text-[var(--color-text-faint)]">Saving connection…</p>}
      {createConnection.isSuccess && <p className="mt-4 text-sm text-[var(--color-text-faint)]">Connected.</p>}
      {createConnection.isError && (
        <ErrorBanner className="mt-6" message={getErrorMessage(createConnection.error)} />
      )}
      {createConnection.isError && (
        <Button className="mt-4" onClick={restartInstall} disabled={!githubApp?.install_url}>
          Try again
        </Button>
      )}
    </main>
  );
}

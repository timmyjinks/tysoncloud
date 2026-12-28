import { useEffect, type ReactNode } from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useAuth } from "@clerk/clerk-react";
import { useCreateGithubConnection, useGithubApp } from "@/lib/api/github";
import { getErrorMessage } from "@/lib/api/client";
import { FullPageMessage } from "@/components/full-page-message";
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

  const popup = isPopup();
  const closeButton = popup && (
    <Button variant="outline" onClick={() => forceClose()}>
      Close window
    </Button>
  );

  if (!installation_id) {
    return (
      <CallbackMessage
        title="GitHub wasn't connected"
        actions={<Button onClick={() => navigate({ to: "/dashboard" })}>Back to dashboard</Button>}
      >
        GitHub didn't send an installation ID. Try connecting again from the top bar.
      </CallbackMessage>
    );
  }

  if (hasOpener()) {
    return (
      <CallbackMessage
        title="Connecting GitHub…"
        actions={
          <Button
            variant="outline"
            onClick={() => {
              notifyOpener(installation_id);
              forceClose();
            }}
          >
            Close window
          </Button>
        }
      >
        This window should close by itself.
      </CallbackMessage>
    );
  }

  if (!isLoaded) {
    return (
      <CallbackMessage title="Connecting GitHub…" actions={closeButton}>
        Loading…
      </CallbackMessage>
    );
  }

  if (!isSignedIn) {
    return (
      <CallbackMessage
        title="Sign in required"
        actions={<Button onClick={() => navigate({ to: "/sign-in" })}>Sign in</Button>}
      >
        Sign in to finish connecting GitHub.
      </CallbackMessage>
    );
  }

  if (createConnection.isError) {
    return (
      <CallbackMessage
        title="GitHub wasn't connected"
        actions={
          <>
            <Button onClick={restartInstall} disabled={!githubApp?.install_url}>
              Try again
            </Button>
            {closeButton}
          </>
        }
      >
        <span role="alert" className="text-[var(--color-bad)]">
          {getErrorMessage(createConnection.error)}
        </span>
      </CallbackMessage>
    );
  }

  if (createConnection.isSuccess) {
    return (
      <CallbackMessage title="GitHub connected" actions={closeButton}>
        {popup ? "You can close this window." : "Taking you back…"}
      </CallbackMessage>
    );
  }

  return <CallbackMessage title="Connecting GitHub…">Saving the connection…</CallbackMessage>;
}

type CallbackMessageProps = {
  title: string;
  actions?: ReactNode;
  children: ReactNode;
};

function CallbackMessage({ title, actions, children }: CallbackMessageProps) {
  return (
    <FullPageMessage>
      <h1 className="text-xl font-semibold text-[var(--color-text)]">{title}</h1>
      <p className="mt-2">{children}</p>
      {actions && <div className="mt-6 flex justify-center gap-2">{actions}</div>}
    </FullPageMessage>
  );
}

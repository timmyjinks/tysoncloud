import { useEffect, useRef } from "react";
import { useCreateGithubConnection, useGithubApp, useGithubConnections } from "@/lib/api/github";

export function useGithubInstall(projectId?: string) {
  const { data: appInfo } = useGithubApp();
  const { data: connections, refetch: refetchGithubConnection } = useGithubConnections();
  const createGithubConnection = useCreateGithubConnection();
  const isGithubConnected = (connections?.length ?? 0) > 0;
  const installUrl = appInfo?.install_url || "";
  const installUrlWithState = installUrl
    ? `${installUrl}${installUrl.includes("?") ? "&" : "?"}state=${encodeURIComponent(projectId ?? "dashboard")}`
    : "";
  const popupRef = useRef<Window | null>(null);
  const handledRef = useRef(false);

  const connect = () => {
    if (!installUrlWithState) return;
    handledRef.current = false;
    try {
      popupRef.current?.close();
    } catch {}
    const w = Math.floor(window.screen.availWidth * 0.8);
    const h = window.screen.availHeight;
    const left = Math.round((window.screen.width - w) / 2);
    const popup = window.open(
      installUrlWithState,
      "tysoncloud-github-install",
      `popup=yes,width=${w},height=${h},left=${left},top=0`,
    );
    if (!popup) {
      window.location.href = installUrlWithState;
      return;
    }
    popupRef.current = popup;
    try {
      popup.focus();
    } catch {}
    const timer = window.setInterval(() => {
      if (popup.closed) {
        window.clearInterval(timer);
        popupRef.current = null;
        refetchGithubConnection();
        return;
      }
      if (handledRef.current) return;
      try {
        const href = popup.location.href;
        if (href.includes("/github/callback") && href.includes("installation_id=")) {
          const url = new URL(href);
          const iid = url.searchParams.get("installation_id");
          const code = url.searchParams.get("code") ?? "";
          if (iid && !handledRef.current) {
            handledRef.current = true;
            window.clearInterval(timer);
            createGithubConnection.mutate(
              { installation_id: Number(iid.replace(/"/g, "")), code },
              {
                onSuccess: () => {
                  try {
                    popup.close();
                  } catch {}
                  popupRef.current = null;
                  refetchGithubConnection();
                },
                onError: () => {
                  try {
                    popup.close();
                  } catch {}
                  popupRef.current = null;
                  refetchGithubConnection();
                },
              },
            );
          }
        }
      } catch {}
    }, 500);
  };

  useEffect(() => {
    const handler = (event: MessageEvent) => {
      if (event.origin !== window.location.origin) return;
      if (event.data?.type !== "github-app-installed") return;
      if (handledRef.current) return;
      const installationId = event.data.installation_id as string | undefined;
      const code = event.data.code as string | undefined;
      if (installationId) {
        handledRef.current = true;
        createGithubConnection.mutate(
          { installation_id: Number(installationId), code: code ?? "" },
          {
            onSuccess: () => {
              try {
                popupRef.current?.close();
              } catch {}
              popupRef.current = null;
              refetchGithubConnection();
            },
            onError: () => {
              try {
                popupRef.current?.close();
              } catch {}
              popupRef.current = null;
              refetchGithubConnection();
            },
          },
        );
      } else {
        try {
          popupRef.current?.close();
        } catch {}
        popupRef.current = null;
        refetchGithubConnection();
      }
    };
    window.addEventListener("message", handler);
    return () => window.removeEventListener("message", handler);
  }, [createGithubConnection, refetchGithubConnection]);

  return { isConnected: isGithubConnected, connect };
}

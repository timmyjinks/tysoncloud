import { useEffect } from "react";
import { useMutationState } from "@tanstack/react-query";
import {
  githubKeys,
  useCreateGithubConnection,
  useGithubApp,
  useGithubConnections,
} from "@/lib/api/github";

let installPopup: Window | null = null;
let installHandled = false;

function closeInstallPopup() {
  try {
    installPopup?.close();
  } catch {}
  installPopup = null;
}

export function useGithubInstall(state: string) {
  const { data: appInfo } = useGithubApp();
  const { refetch } = useGithubConnections();
  const { mutate } = useCreateGithubConnection();
  const latestAttempt = useMutationState({
    filters: { mutationKey: githubKeys.connect },
    select: (mutation) => mutation.state,
  }).at(-1);

  const installUrl = appInfo?.install_url || "";

  const finishInstall = (installationId: number, code: string) => {
    installHandled = true;
    mutate(
      { installation_id: installationId, code },
      {
        onSettled: () => {
          closeInstallPopup();
          void refetch();
        },
      },
    );
  };

  const connect = () => {
    if (!installUrl) return;
    const url = `${installUrl}${installUrl.includes("?") ? "&" : "?"}state=${encodeURIComponent(state)}`;
    installHandled = false;
    closeInstallPopup();
    const width = Math.floor(window.screen.availWidth * 0.8);
    const height = window.screen.availHeight;
    const left = Math.round((window.screen.width - width) / 2);
    const popup = window.open(
      url,
      "tysoncloud-github-install",
      `popup=yes,width=${width},height=${height},left=${left},top=0`,
    );
    if (!popup) {
      window.location.href = url;
      return;
    }
    installPopup = popup;
    try {
      popup.focus();
    } catch {}
    const timer = window.setInterval(() => {
      if (popup.closed) {
        window.clearInterval(timer);
        if (installPopup === popup) installPopup = null;
        void refetch();
        return;
      }
      if (installHandled) return;
      try {
        const href = popup.location.href;
        if (!href.includes("/github/callback") || !href.includes("installation_id=")) return;
        const params = new URL(href).searchParams;
        const installationId = params.get("installation_id");
        if (!installationId) return;
        window.clearInterval(timer);
        finishInstall(Number(installationId.replace(/"/g, "")), params.get("code") ?? "");
      } catch {}
    }, 500);
  };

  useEffect(() => {
    const handler = (event: MessageEvent) => {
      if (event.origin !== window.location.origin) return;
      if (event.data?.type !== "github-app-installed") return;
      if (installHandled) return;
      const { installation_id: installationId, code } = event.data;
      if (installationId) {
        finishInstall(Number(installationId), code ?? "");
      } else {
        closeInstallPopup();
        void refetch();
      }
    };
    window.addEventListener("message", handler);
    return () => window.removeEventListener("message", handler);
  }, [mutate, refetch]);

  return {
    connect,
    canConnect: !!installUrl,
    isConnecting: latestAttempt?.status === "pending",
    connectError: latestAttempt?.status === "error" ? latestAttempt.error : null,
  };
}

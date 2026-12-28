import { UserButton } from "@clerk/clerk-react";
import { Github } from "lucide-react";
import { Breadcrumbs } from "@/components/breadcrumbs";
import { useGithubInstall } from "@/lib/use-github-install";

type AppHeaderProps = {
  projectId?: string;
};

export function AppHeader({ projectId }: AppHeaderProps) {
  const { isConnected, connect } = useGithubInstall(projectId);

  return (
    <header className="border-b border-[var(--color-border)]">
      <div className="mx-auto flex h-14 max-w-4xl items-center justify-between gap-4 px-4 sm:px-6 lg:px-8">
        <Breadcrumbs />
        <div className="flex shrink-0 items-center gap-4">
          <button
            type="button"
            onClick={connect}
            title={isConnected ? "Manage the GitHub connection" : undefined}
            className="flex h-9 cursor-pointer items-center gap-2 text-sm text-[var(--color-text-muted)] hover:text-[var(--color-accent)]"
          >
            <Github className="h-4 w-4" aria-hidden="true" />
            <span className="max-sm:sr-only">
              {isConnected ? "GitHub connected" : "Connect GitHub"}
            </span>
            {isConnected && (
              <span
                aria-hidden="true"
                className="h-2 w-2 rounded-full bg-[var(--color-good)] sm:hidden"
              />
            )}
          </button>
          <UserButton />
        </div>
      </div>
    </header>
  );
}

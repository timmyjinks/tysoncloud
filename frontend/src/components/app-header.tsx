import { Link } from "@tanstack/react-router";
import { UserButton } from "@clerk/clerk-react";
import { Github } from "lucide-react";
import { useProject } from "@/lib/api/projects";
import { SITE_NAME } from "@/lib/site";
import { useGithubInstall } from "@/lib/use-github-install";

type AppHeaderProps = {
  projectId?: string;
};

export function AppHeader({ projectId }: AppHeaderProps) {
  const { data: project } = useProject(projectId ?? "");
  const { isConnected, connect } = useGithubInstall(projectId);

  return (
    <header className="border-b border-[var(--color-border)]">
      <div className="mx-auto flex h-14 max-w-4xl items-center justify-between gap-4 px-4 sm:px-6 lg:px-8">
        <nav aria-label="Main" className="flex min-w-0 items-center gap-2">
          <Link to="/dashboard" className="font-semibold">
            {SITE_NAME}
          </Link>
          {projectId && project && (
            <>
              <span aria-hidden="true" className="text-[var(--color-text-faint)]">
                /
              </span>
              <Link
                to="/projects/$projectId"
                params={{ projectId }}
                className="truncate text-[var(--color-text-muted)] hover:text-[var(--color-text)]"
              >
                {project.name}
              </Link>
            </>
          )}
        </nav>
        <div className="flex shrink-0 items-center gap-4">
          <button
            type="button"
            onClick={connect}
            title={isConnected ? "Manage the GitHub connection" : undefined}
            className="flex h-9 cursor-pointer items-center gap-2 text-sm text-[var(--color-text-muted)] hover:text-[var(--color-text)]"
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

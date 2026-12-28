import { Link, useLocation } from "@tanstack/react-router";
import { ChevronLeft } from "lucide-react";
import { useProject } from "@/lib/api/projects";
import { SITE_NAME } from "@/lib/site";
import { useCurrentResource } from "@/lib/use-current-resource";
import { cn } from "@/lib/utils";

type Crumb = { label: string; to: string; env?: string };

const PAGE_LABELS: [RegExp, string][] = [
  [/^\/dashboard\/new$/, "New project"],
  [/\/github_services\/new$/, "New GitHub service"],
  [/\/services\/new$/, "New service"],
  [/\/databases\/new$/, "New database"],
  [/\/config$/, "Config"],
  [/\/logs$/, "Logs"],
  [/\/edit$/, "Edit"],
];

export function Breadcrumbs() {
  const pathname = useLocation({ select: (l) => l.pathname.replace(/\/$/, "") });
  const { projectId, path, name, env } = useCurrentResource();
  const { data: project } = useProject(projectId);

  const crumbs: Crumb[] = [{ label: SITE_NAME, to: "/dashboard" }];
  if (projectId) crumbs.push({ label: project?.name ?? "Project", to: `/projects/${projectId}`, env });
  if (path) crumbs.push({ label: name ?? "…", to: path, env });
  const page = PAGE_LABELS.find(([pattern]) => pattern.test(pathname))?.[1];
  if (page) crumbs.push({ label: page, to: pathname, env });

  const last = crumbs.length - 1;
  const parent = crumbs[last - 1];

  return (
    <nav aria-label="Breadcrumb" className="min-w-0">
      {parent && (
        <Link
          to={parent.to}
          search={{ env: parent.env } as never}
          className="flex h-9 min-w-0 items-center gap-1 text-[var(--color-text-muted)] hover:text-[var(--color-text)] sm:hidden"
        >
          <ChevronLeft className="h-4 w-4 shrink-0" aria-hidden="true" />
          <span className="sr-only">Back to </span>
          <span className="truncate">{parent.label}</span>
        </Link>
      )}
      <ol className={cn("flex min-w-0 items-center gap-2", parent && "max-sm:hidden")}>
        {crumbs.map((crumb, i) => (
          <li
            key={crumb.to}
            className={cn("flex items-center gap-2", i === 0 || i > 2 ? "shrink-0" : "min-w-0")}
          >
            {i > 0 && (
              <span aria-hidden="true" className="text-[var(--color-text-faint)]">
                /
              </span>
            )}
            <Link
              to={crumb.to}
              search={{ env: crumb.env } as never}
              aria-current={i === last ? "page" : undefined}
              title={crumb.label}
              className={cn(
                "truncate underline-offset-4 hover:underline",
                i === 0 && "font-semibold",
                i > 0 && i < last && "text-[var(--color-text-muted)] hover:text-[var(--color-text)]",
              )}
            >
              {crumb.label}
            </Link>
          </li>
        ))}
      </ol>
    </nav>
  );
}

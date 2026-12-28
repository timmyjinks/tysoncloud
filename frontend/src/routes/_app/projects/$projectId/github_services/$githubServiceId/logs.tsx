import { createFileRoute } from "@tanstack/react-router";
import { LogsPage } from "@/components/logs-page";
import { pageHead } from "@/lib/site";

export const Route = createFileRoute("/_app/projects/$projectId/github_services/$githubServiceId/logs")({
  validateSearch: (search: Record<string, unknown>): { env?: string } => ({
    env: typeof search.env === "string" ? search.env : undefined,
  }),
  head: pageHead("Logs"),
  component: LogsPage,
});

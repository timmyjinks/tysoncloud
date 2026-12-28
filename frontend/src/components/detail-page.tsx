import type { ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { MoreVertical, Pencil, RefreshCw, Trash2 } from "lucide-react";
import { PageBody } from "@/components/page-body";
import { PageHeader } from "@/components/page-header";
import { Button, buttonVariants } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuItem } from "@/components/ui/dropdown-menu";
import type { PreviewEnvironmentService } from "@/lib/api/types";

type DetailPageProps = {
  title: string;
  notice?: ReactNode;
  actions: ReactNode;
  children: ReactNode;
};

export function DetailPage({ title, notice, actions, children }: DetailPageProps) {
  return (
    <PageBody>
      <PageHeader title={title}>{actions}</PageHeader>
      {notice}
      {children}
    </PageBody>
  );
}

export function DetailSection({
  title,
  action,
  children,
}: {
  title: string;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="mt-10">
      <div className="mb-2 flex min-h-8 items-center justify-between gap-4">
        <h2 className="lowercase text-[var(--color-accent)]">{title}</h2>
        {action}
      </div>
      {children}
    </section>
  );
}

type DetailActionsProps = {
  label: string;
  logsTo?: string;
  env?: string;
  onRedeploy?: () => void;
  redeploying?: boolean;
  onUpdate?: () => void;
  onDelete: () => void;
};

export function DetailActions({
  label,
  logsTo,
  env,
  onRedeploy,
  redeploying,
  onUpdate,
  onDelete,
}: DetailActionsProps) {
  return (
    <>
      {logsTo && (
        <Link
          to={logsTo}
          search={{ env } as never}
          className={buttonVariants({ variant: "outline", size: "sm" })}
        >
          Logs
        </Link>
      )}
      <DropdownMenu
        trigger={
          <Button variant="ghost" size="icon" aria-label={label} className="h-9 w-9">
            <MoreVertical className="h-4 w-4" />
          </Button>
        }
      >
        {onRedeploy && (
          <DropdownMenuItem onClick={onRedeploy}>
            <RefreshCw className="h-4 w-4" />
            {redeploying ? "Redeploying…" : "Redeploy"}
          </DropdownMenuItem>
        )}
        {onUpdate && (
          <DropdownMenuItem onClick={onUpdate}>
            <Pencil className="h-4 w-4" />
            Update
          </DropdownMenuItem>
        )}
        <DropdownMenuItem destructive onClick={onDelete}>
          <Trash2 className="h-4 w-4" />
          Delete
        </DropdownMenuItem>
      </DropdownMenu>
    </>
  );
}

type PreviewNoticeProps = {
  entry: PreviewEnvironmentService;
  namespace?: string;
  children: ReactNode;
};

export function PreviewNotice({ entry, namespace, children }: PreviewNoticeProps) {
  return (
    <p className="mb-6 text-sm text-[var(--color-text-muted)]">
      Preview {entry.env_name}
      {entry.pr_url && (
        <>
          {" "}
          from{" "}
          <a
            href={entry.pr_url}
            target="_blank"
            rel="noreferrer"
            className="text-[var(--color-text)] underline decoration-[var(--color-text-faint)] underline-offset-4 hover:text-[var(--color-accent)]"
          >
            #{entry.pr}
          </a>
        </>
      )}
      . {children}
      {namespace && (
        <span className="block font-mono text-[var(--color-text-faint)]">{namespace}</span>
      )}
    </p>
  );
}

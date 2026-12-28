import type { FormEventHandler, ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { ErrorBanner } from "@/components/error-banner";
import { PageBody } from "@/components/page-body";
import { PageHeader } from "@/components/page-header";
import { Button, buttonVariants } from "@/components/ui/button";

interface FormShellProps {
  title: string;
  description?: string;
  onSubmit: FormEventHandler;
  children: ReactNode;
  error?: string | null;
  errorIssues?: { line?: number | null; message: string }[];
  pending?: boolean;
  submitLabel: string;
  pendingLabel: string;
  cancelTo: string;
}

export function FormShell({
  title,
  description,
  onSubmit,
  children,
  error,
  errorIssues,
  pending = false,
  submitLabel,
  pendingLabel,
  cancelTo,
}: FormShellProps) {
  return (
    <PageBody>
      <div className="max-w-xl">
        <PageHeader title={title} description={description} />

        <form className="space-y-6" onSubmit={onSubmit}>
          {children}

          {error && (
            <ErrorBanner message={error}>
              {errorIssues?.length ? (
                <ul className="space-y-1">
                  {errorIssues.map((issue, i) => (
                    <li key={i}>
                      {issue.line != null && <span className="font-mono">line {issue.line}: </span>}
                      {issue.message}
                    </li>
                  ))}
                </ul>
              ) : null}
            </ErrorBanner>
          )}

          <div className="flex gap-2 pt-2">
            <Button type="submit" disabled={pending}>
              {pending ? pendingLabel : submitLabel}
            </Button>
            <Link to={cancelTo as never} className={buttonVariants({ variant: "ghost" })}>
              Cancel
            </Link>
          </div>
        </form>
      </div>
    </PageBody>
  );
}

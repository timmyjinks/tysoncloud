import type { ReactNode } from "react";
import { cn } from "@/lib/utils";
import { StatusDot } from "@/components/status-dot";
import { CopyButton } from "@/components/copy-button";

type MetaRow = {
  label: string;
  value: string;
  content?: ReactNode;
  mono?: boolean;
  href?: string;
  status?: boolean;
  copyable?: boolean;
};

type ResourceMetaCardProps = {
  meta: MetaRow[];
};

export function ResourceMetaCard({ meta }: ResourceMetaCardProps) {
  return (
    <dl className="divide-y divide-[var(--color-border)] border-y border-[var(--color-border)] text-sm">
      {meta.map((row) => (
        <div
          key={row.label}
          className="grid min-h-10 grid-cols-[8rem_minmax(0,1fr)] items-center gap-4 py-1.5 sm:grid-cols-[10rem_minmax(0,1fr)]"
        >
          <dt className="text-[var(--color-text-faint)]">{row.label}</dt>
          <dd className={cn("flex items-center gap-2", row.mono && "font-mono")}>
            {row.content ? (
              row.content
            ) : row.status ? (
              <>
                <StatusDot status={row.value} />
                <span className="capitalize">{row.value}</span>
              </>
            ) : row.href ? (
              <a
                href={row.href}
                target="_blank"
                rel="noreferrer"
                className="min-w-0 wrap-anywhere underline decoration-[var(--color-text-faint)] underline-offset-4 hover:text-[var(--color-accent)]"
              >
                {row.value}
              </a>
            ) : (
              <span className="min-w-0 wrap-anywhere">{row.value}</span>
            )}
            {row.copyable && row.value && (
              <CopyButton value={row.value} label={`Copy ${row.label}`} className="ml-auto" />
            )}
          </dd>
        </div>
      ))}
    </dl>
  );
}

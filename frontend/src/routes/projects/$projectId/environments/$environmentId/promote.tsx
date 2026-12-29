import { useState } from "react";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { AlertTriangle, Database as DatabaseIcon, Github, Server } from "lucide-react";
import { useEnvironments, usePromote, usePromotion } from "@/lib/api/environments";
import { ApiRequestError, getErrorMessage } from "@/lib/api/client";
import type { Promotion, PromotionItem } from "@/lib/api/types";
import { ErrorBanner } from "@/components/error-banner";
import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";

export const Route = createFileRoute("/projects/$projectId/environments/$environmentId/promote")({
  component: PromotePage,
});

const ICONS = { service: Server, github_service: Github, database: DatabaseIcon };

function canPromote(item: PromotionItem): boolean {
  return item.action === "create" || item.action === "update";
}

function PromotePage() {
  const { projectId, environmentId } = Route.useParams();
  const navigate = useNavigate();
  const { data: environments } = useEnvironments(projectId);
  const name = environments?.find((e) => e.id === environmentId)?.name ?? "environment";
  const { data: plan, error, isFetching, refetch } = usePromotion(projectId, environmentId);
  const promote = usePromote(projectId, environmentId);

  return (
    <main className="mx-auto max-w-4xl px-4 py-10 sm:px-6 lg:px-8">
      <Link
        to="/projects/$projectId"
        params={{ projectId }}
        search={{ env: environmentId }}
        className="text-base text-[var(--color-text-muted)] hover:text-[var(--color-accent)]"
      >
        ← Back to {name}
      </Link>
      <div className="mt-5">
        <PageHeader
          title={`Promote ${name}`}
          description="Review what's different, then deploy it to production"
        />
      </div>

      {promote.error && (
        <ErrorBanner className="mb-4" message={getErrorMessage(promote.error)} />
      )}
      {error && !isFetching && (
        <ErrorBanner message={getErrorMessage(error)} onRetry={() => refetch()} retryLabel="Retry" />
      )}
      {isFetching && (
        <p className="text-base text-[var(--color-text-faint)]">comparing with production…</p>
      )}

      {plan && !isFetching && (
        <Review
          key={plan.fingerprint}
          name={name}
          plan={plan}
          pending={promote.isPending}
          onPromote={(items) =>
            promote.mutate(
              { fingerprint: plan.fingerprint, items },
              {
                onSuccess: () => navigate({ to: "/projects/$projectId", params: { projectId } }),
                onError: (err) => {
                  if (err instanceof ApiRequestError && err.status === 409) refetch();
                },
              },
            )
          }
        />
      )}
    </main>
  );
}

type ReviewProps = {
  name: string;
  plan: Promotion;
  pending: boolean;
  onPromote: (keys: string[]) => void;
};

function Review({ name, plan, pending, onPromote }: ReviewProps) {
  const promotable = plan.items.filter(canPromote);
  const blocked = plan.items.filter((i) => i.action === "blocked");
  const unchanged = plan.items.filter((i) => i.action === "unchanged");
  const onlyInProduction = plan.items.filter((i) => i.action === "only_in_production");
  const [selected, setSelected] = useState(() => new Set(promotable.map((i) => i.key)));

  // A new item can use other new items, which then have to be promoted with it.
  const toggle = (item: PromotionItem) => {
    const next = new Set(selected);
    const visit = (key: string) => {
      if (selected.has(item.key)) {
        if (!next.delete(key)) return;
        promotable.filter((i) => i.requires.includes(key)).forEach((i) => visit(i.key));
      } else {
        if (next.has(key)) return;
        next.add(key);
        promotable.find((i) => i.key === key)?.requires.forEach(visit);
      }
    };
    visit(item.key);
    setSelected(next);
  };

  const nameOf = (key: string) => plan.items.find((i) => i.key === key)?.name ?? key;
  const chosen = promotable.filter((i) => selected.has(i.key));

  return (
    <>
      {promotable.length === 0 ? (
        <div className="rounded-lg border border-dashed border-[var(--color-border-strong)] p-12 text-center text-base text-[var(--color-text-muted)]">
          There&apos;s nothing to promote right now.
        </div>
      ) : (
        <ul className="divide-y divide-[var(--color-border)] rounded-lg border border-[var(--color-border)] bg-[var(--color-surface)]">
          {promotable.map((item) => (
            <li key={item.key} className="flex gap-4 px-5 py-4">
              <Checkbox
                aria-label={`Promote ${item.name}`}
                checked={selected.has(item.key)}
                onChange={() => toggle(item)}
                className="mt-1"
              />
              <div className="min-w-0 flex-1">
                <ItemTitle item={item}>
                  <Badge>{item.action === "create" ? "New" : "Update"}</Badge>
                </ItemTitle>
                <Changes item={item} />
                <Notes item={item} environment={name} nameOf={nameOf} />
              </div>
            </li>
          ))}
        </ul>
      )}

      <OtherItems title="Can't be promoted" items={blocked} />
      <OtherItems title="Only in production, stays as it is" items={onlyInProduction} />
      <OtherItems title="No changes" items={unchanged} />

      {promotable.length > 0 && (
        <div className="mt-8 border-t border-[var(--color-border)] pt-5">
          <ul className="list-disc space-y-1 pl-5 text-sm text-[var(--color-text-muted)]">
            <li>
              Production&apos;s own variables, domains and data stay as they are for everything that
              already exists there.
            </li>
            {chosen.some((i) => i.type === "github_service") && (
              <li>
                The next push to a service&apos;s production branch deploys over the commit you
                promote. Merge it there too if you want to keep it.
              </li>
            )}
          </ul>
          <Button
            className="mt-5"
            disabled={chosen.length === 0 || pending}
            onClick={() => onPromote(chosen.map((i) => i.key))}
          >
            {pending ? "Starting…" : `Deploy ${chosen.length} to production`}
          </Button>
        </div>
      )}
    </>
  );
}

function ItemTitle({ item, children }: { item: PromotionItem; children?: React.ReactNode }) {
  const Icon = ICONS[item.type];
  return (
    <div className="flex items-center gap-3">
      <Icon className="h-4 w-4 shrink-0 text-[var(--color-text-faint)]" aria-hidden />
      <span className="truncate font-sans text-lg font-medium text-[var(--color-text)]">
        {item.name}
      </span>
      {children}
    </div>
  );
}

function Changes({ item }: { item: PromotionItem }) {
  if (item.changes.length === 0) return null;
  const show = (field: string, value: string) => (field === "commit" ? value.slice(0, 7) : value);
  return (
    <dl className="mt-2 space-y-1 font-mono text-sm">
      {item.changes.map(({ field, from, to }) => (
        <div key={field} className="flex gap-3">
          <dt className="w-28 shrink-0 text-[var(--color-text-faint)]">{field}</dt>
          <dd className="min-w-0 break-all text-[var(--color-text)]">
            {item.action !== "create" && (
              <>
                <span className="text-[var(--color-text-faint)]">
                  {show(field, from) || "unknown"}
                </span>
                {" → "}
              </>
            )}
            {show(field, to) || "unknown"}
          </dd>
        </div>
      ))}
    </dl>
  );
}

type NotesProps = {
  item: PromotionItem;
  environment: string;
  nameOf: (key: string) => string;
};

function Notes({ item, environment, nameOf }: NotesProps) {
  const isNew = item.action === "create";
  return (
    <div className="mt-2 space-y-1 text-sm text-[var(--color-text-muted)]">
      {isNew && item.type === "database" && <p>Starts empty. No data is copied.</p>}
      {isNew && item.type !== "database" && (
        <p>
          Gets a new domain and a copy of {environment}&apos;s variables, changed to point to
          production.
        </p>
      )}
      {item.requires.length > 0 && (
        <p>
          Needs <span className="font-mono">{item.requires.map(nameOf).join(", ")}</span>, which is
          new too.
        </p>
      )}
      {item.status === "failed" && <Warning>This is failing in {environment}.</Warning>}
      {item.missing_env.length > 0 && (
        <Warning>
          Production doesn&apos;t have{" "}
          <span className="font-mono">{item.missing_env.join(", ")}</span>. Values aren&apos;t
          copied, so add {item.missing_env.length === 1 ? "it" : "them"} to production first if this
          version needs {item.missing_env.length === 1 ? "it" : "them"}.
        </Warning>
      )}
    </div>
  );
}

function Warning({ children }: { children: React.ReactNode }) {
  return (
    <p className="flex items-start gap-2 text-[var(--color-warn)]">
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
      <span className="min-w-0 break-words">{children}</span>
    </p>
  );
}

function OtherItems({ title, items }: { title: string; items: PromotionItem[] }) {
  if (items.length === 0) return null;
  return (
    <section className="mt-8">
      <h2 className="mb-3 text-base font-medium text-[var(--color-text-muted)]">{title}</h2>
      <ul className="divide-y divide-[var(--color-border)] rounded-lg border border-[var(--color-border)]">
        {items.map((item) => (
          <li key={item.key} className="px-5 py-3">
            <ItemTitle item={item} />
            {item.action === "blocked" && (
              <>
                <Changes item={item} />
                <p className="mt-2 text-sm text-[var(--color-text-muted)]">{item.reason}</p>
              </>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}

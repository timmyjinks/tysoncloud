import { CopyButton } from "@/components/copy-button";
import { DetailSection } from "@/components/detail-page";
import { cleanEnvValue, formatEnvLines } from "@/lib/utils";

type EnvVarsProps = {
  env?: Record<string, string> | null;
  emptyText?: string;
};

export function EnvVars({ env, emptyText = "No environment variables set." }: EnvVarsProps) {
  const entries = Object.entries(env ?? {});

  return (
    <DetailSection
      title="Environment variables"
      action={
        entries.length > 0 && (
          <CopyButton label="Copy all environment variables" value={formatEnvLines(env ?? {})} />
        )
      }
    >
      {entries.length > 0 ? (
        <div className="divide-y divide-[var(--color-border)] border-y border-[var(--color-border)]">
          {entries.map(([key, value]) => (
            <CopyButton
              key={key}
              label={`Copy ${key}=${value}`}
              value={`${key}=${cleanEnvValue(value)}`}
            >
              {key}
              <span className="text-[var(--color-text-faint)]">={cleanEnvValue(value)}</span>
            </CopyButton>
          ))}
        </div>
      ) : (
        <p className="text-sm text-[var(--color-text-faint)]">{emptyText}</p>
      )}
    </DetailSection>
  );
}

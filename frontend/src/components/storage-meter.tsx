import { cn, formatBytes } from "@/lib/utils";
import type { DatabaseUsage } from "@/lib/api/types";

const GB = 1024 ** 3;
const NEARLY_FULL = 0.9;

type StorageMeterProps = {
  storageGB: number;
  usage?: DatabaseUsage;
  loading: boolean;
};

export function StorageMeter({ storageGB, usage, loading }: StorageMeterProps) {
  if (!usage?.available || usage.data_bytes === undefined || storageGB <= 0) {
    return (
      <span>
        {storageGB} GB{" "}
        <span className="text-[var(--color-text-faint)]">
          {loading ? "· checking usage…" : "· usage unavailable"}
        </span>
      </span>
    );
  }

  const total = storageGB * GB;
  const wal = usage.wal_bytes;
  const used = usage.data_bytes + (wal ?? 0);
  const ratio = used / total;
  const scale = Math.max(total, used);
  const full = ratio >= NEARLY_FULL;
  const percent = ratio > 0 && ratio < 0.01 ? "<1%" : `${Math.round(ratio * 100)}%`;
  const summary = `${formatBytes(used)} of ${storageGB} GB used`;

  const parts = [
    { label: "Data", bytes: usage.data_bytes, color: full ? "bg-[var(--color-bad)]" : "bg-[var(--color-text)]" },
    ...(wal === undefined
      ? []
      : [{ label: "WAL", bytes: wal, color: "bg-[var(--color-text-faint)]" }]),
  ];

  return (
    <div className="w-full py-1.5">
      <div className="flex flex-wrap justify-between gap-x-4">
        <span>{summary}</span>
        <span className={full ? "text-[var(--color-bad)]" : "text-[var(--color-text-faint)]"}>
          {ratio > 1 ? `Over limit · ${percent}` : full ? `Almost full · ${percent}` : percent}
        </span>
      </div>
      <div
        role="meter"
        aria-label="Storage used"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.min(100, Math.round(ratio * 100))}
        aria-valuetext={summary}
        className="my-2 flex h-2 gap-0.5 overflow-hidden rounded-sm bg-[var(--color-border-strong)]"
      >
        {parts.map((part) => (
          <div
            key={part.label}
            title={`${part.label}: ${formatBytes(part.bytes)}`}
            className={cn("min-w-0.5 rounded-r-sm", part.color)}
            style={{ width: `${(part.bytes / scale) * 100}%` }}
          />
        ))}
      </div>
      <ul className="flex flex-wrap gap-x-4 text-[var(--color-text-muted)]">
        {parts.map((part) => (
          <li key={part.label} className="flex items-center gap-1.5">
            <span aria-hidden="true" className={cn("h-2 w-2 rounded-sm", part.color)} />
            {part.label} {formatBytes(part.bytes)}
          </li>
        ))}
      </ul>
    </div>
  );
}

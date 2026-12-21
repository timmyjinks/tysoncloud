import { useState } from "react";
import { Download, ExternalLink, Loader2, RefreshCw, ShieldCheck } from "lucide-react";
import {
  isScanInProgress,
  useDownloadSbom,
  useImageScan,
  useRescanImage,
  type ScanServiceKind,
} from "@/lib/api/scans";
import { getErrorMessage } from "@/lib/api/client";
import type { ImageScan, Severity } from "@/lib/api/types";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/error-banner";
import { cn } from "@/lib/utils";

const SEVERITIES: { key: Severity; label: string; summaryKey: keyof ImageScan["summary"] }[] = [
  { key: "CRITICAL", label: "Critical", summaryKey: "critical" },
  { key: "HIGH", label: "High", summaryKey: "high" },
  { key: "MEDIUM", label: "Medium", summaryKey: "medium" },
  { key: "LOW", label: "Low", summaryKey: "low" },
  { key: "UNKNOWN", label: "Unknown", summaryKey: "unknown" },
];

const SEVERITY_STYLES: Record<Severity, string> = {
  CRITICAL: "border-[var(--color-bad)] bg-[var(--color-bad)] text-white",
  HIGH: "border-[var(--color-bad)] bg-[var(--color-bad-soft)] text-[var(--color-bad)]",
  MEDIUM: "border-[var(--color-warn)] bg-[var(--color-warn-soft)] text-[var(--color-warn)]",
  LOW: "border-[var(--color-border-strong)] text-[var(--color-text-muted)]",
  UNKNOWN: "border-[var(--color-border)] text-[var(--color-text-faint)]",
};

const COLLAPSED_ROWS = 10;

function formatAgo(iso?: string) {
  if (!iso) return "";
  const seconds = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000));
  if (seconds < 60) return "just now";
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.round(minutes / 60);
  if (hours < 48) return `${hours}h ago`;
  return `${Math.round(hours / 24)}d ago`;
}

function sbomFilename(serviceName: string, scan: ImageScan) {
  const safe = serviceName.replace(/[^a-zA-Z0-9_-]/g, "-") || "service";
  return `${safe}-sbom-${scan.id.slice(0, 8)}.cdx.json`;
}

type SecurityScanSectionProps = {
  projectId: string;
  kind: ScanServiceKind;
  serviceId: string;
  serviceName: string;
};

export function SecurityScanSection({ projectId, kind, serviceId, serviceName }: SecurityScanSectionProps) {
  const { data: scan, isLoading, error, refetch } = useImageScan(projectId, kind, serviceId);
  const rescan = useRescanImage(projectId, kind, serviceId);
  const download = useDownloadSbom(projectId, kind, serviceId);
  const [filter, setFilter] = useState<Severity | null>(null);
  const [expanded, setExpanded] = useState(false);

  const inProgress = isScanInProgress(scan) || rescan.isPending;
  const hasSbom = scan?.status === "completed";

  const vulns = (scan?.vulnerabilities ?? []).filter((v) => !filter || v.severity === filter);
  const visible = expanded ? vulns : vulns.slice(0, COLLAPSED_ROWS);
  const actionError = rescan.error ?? download.error;

  return (
    <section className="mt-8">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-display text-lg font-semibold text-[var(--color-text)]">Security</h2>
        <div className="flex items-center gap-2">
          <Button
            variant="outline"
            size="sm"
            disabled={!hasSbom || download.isPending}
            onClick={() => scan && download.mutate(sbomFilename(serviceName, scan))}
          >
            <Download className="h-4 w-4" />
            {download.isPending ? "Downloading…" : "SBOM"}
          </Button>
          <Button variant="outline" size="sm" disabled={inProgress} onClick={() => rescan.mutate()}>
            <RefreshCw className={cn("h-4 w-4", inProgress && "animate-spin")} />
            {inProgress ? "Scanning…" : scan ? "Rescan" : "Scan now"}
          </Button>
        </div>
      </div>

      {actionError && <ErrorBanner className="mb-3" message={getErrorMessage(actionError)} />}

      <div className="rounded-lg border border-[var(--color-border)] bg-[var(--color-surface)]">
        {error ? (
          <div className="p-4">
            <ErrorBanner message={getErrorMessage(error)} onRetry={() => refetch()} retryLabel="Retry" />
          </div>
        ) : isLoading ? (
          <p className="px-5 py-4 text-base text-[var(--color-text-faint)]">loading scan…</p>
        ) : !scan ? (
          <p className="px-5 py-4 text-base text-[var(--color-text-faint)]">
            This image hasn't been scanned yet. Scans run automatically after each deploy.
          </p>
        ) : isScanInProgress(scan) ? (
          <div className="flex items-center gap-3 px-5 py-4 text-base text-[var(--color-text-muted)]">
            <Loader2 className="h-4 w-4 animate-spin" />
            {scan.status === "pending" ? "Queued for scanning…" : "Generating SBOM and checking for vulnerabilities…"}
          </div>
        ) : scan.status === "failed" ? (
          <div className="p-4">
            <ErrorBanner message={scan.error || "The last scan failed."}>
              <span className="font-mono">{scan.image}</span> · {formatAgo(scan.completed_at ?? scan.created_at)}
            </ErrorBanner>
          </div>
        ) : (
          <CompletedScan
            scan={scan}
            filter={filter}
            onFilter={(s) => {
              setFilter((cur) => (cur === s ? null : s));
              setExpanded(false);
            }}
            rows={visible}
            totalRows={vulns.length}
            expanded={expanded}
            onToggleExpanded={() => setExpanded((e) => !e)}
          />
        )}
      </div>
    </section>
  );
}

type CompletedScanProps = {
  scan: ImageScan;
  filter: Severity | null;
  onFilter: (s: Severity) => void;
  rows: ImageScan["vulnerabilities"];
  totalRows: number;
  expanded: boolean;
  onToggleExpanded: () => void;
};

function CompletedScan({ scan, filter, onFilter, rows, totalRows, expanded, onToggleExpanded }: CompletedScanProps) {
  const total = scan.vulnerabilities.length;

  return (
    <>
      <div className="flex flex-wrap items-center gap-2 px-5 pt-4">
        {SEVERITIES.map(({ key, label, summaryKey }) => {
          const count = scan.summary[summaryKey];
          return (
            <button
              key={key}
              type="button"
              disabled={count === 0}
              aria-pressed={filter === key}
              onClick={() => onFilter(key)}
              className={cn(
                "inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 font-mono text-xs transition-opacity cursor-pointer disabled:cursor-default disabled:opacity-40",
                SEVERITY_STYLES[key],
                filter && filter !== key && "opacity-40",
              )}
            >
              <span className="font-semibold">{count}</span>
              {label}
            </button>
          );
        })}
      </div>
      <p className="px-5 pt-2 pb-4 text-sm text-[var(--color-text-faint)]">
        {scan.package_count} packages · scanned {formatAgo(scan.completed_at)} ·{" "}
        <span className="font-mono">{scan.image}</span>
      </p>

      {total === 0 ? (
        <div className="flex items-center gap-2 border-t border-[var(--color-border)] px-5 py-4 text-base text-[var(--color-good)]">
          <ShieldCheck className="h-4 w-4" />
          No known vulnerabilities.
        </div>
      ) : (
        <div className="border-t border-[var(--color-border)]">
          <div className="overflow-x-auto">
            <table className="w-full min-w-[560px] text-left text-sm">
              <thead className="text-xs uppercase tracking-wide text-[var(--color-text-faint)]">
                <tr>
                  <th className="px-5 py-2 font-medium">Severity</th>
                  <th className="px-3 py-2 font-medium">Vulnerability</th>
                  <th className="px-3 py-2 font-medium">Package</th>
                  <th className="px-3 py-2 font-medium">Installed</th>
                  <th className="px-5 py-2 font-medium">Fixed in</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((v) => (
                  <tr key={`${v.id}|${v.package}|${v.installed_version}`} className="border-t border-[var(--color-border)] align-top">
                    <td className="px-5 py-2.5">
                      <span className={cn("inline-block rounded-full border px-2 py-0.5 font-mono text-[11px]", SEVERITY_STYLES[v.severity])}>
                        {v.severity.toLowerCase()}
                      </span>
                    </td>
                    <td className="px-3 py-2.5">
                      {v.url ? (
                        <a
                          href={v.url}
                          target="_blank"
                          rel="noreferrer"
                          className="inline-flex items-center gap-1 font-mono text-[var(--color-text)] hover:text-[var(--color-accent)]"
                        >
                          {v.id}
                          <ExternalLink className="h-3 w-3" />
                        </a>
                      ) : (
                        <span className="font-mono text-[var(--color-text)]">{v.id}</span>
                      )}
                      {v.title && <p className="mt-0.5 line-clamp-1 text-xs text-[var(--color-text-faint)]">{v.title}</p>}
                    </td>
                    <td className="px-3 py-2.5 font-mono text-[var(--color-text)]">{v.package}</td>
                    <td className="px-3 py-2.5 font-mono text-[var(--color-text-muted)]">{v.installed_version}</td>
                    <td className="px-5 py-2.5 font-mono">
                      {v.fixed_version ? (
                        <span className="text-[var(--color-good)]">{v.fixed_version}</span>
                      ) : (
                        <span className="text-[var(--color-text-faint)]">no fix yet</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {totalRows > COLLAPSED_ROWS && (
            <button
              type="button"
              onClick={onToggleExpanded}
              className="w-full border-t border-[var(--color-border)] px-5 py-2.5 text-left font-mono text-sm text-[var(--color-text-muted)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-text)] cursor-pointer"
            >
              {expanded ? "Show fewer" : `Show all ${totalRows}`}
            </button>
          )}
        </div>
      )}
    </>
  );
}

import { useMemo, useState } from "react";
import { LogViewer } from "@/components/log-viewer";
import { LoadState } from "@/components/page-body";
import { StatusDot } from "@/components/status-dot";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { getErrorMessage } from "@/lib/api/client";
import { useLogStream, type LogStreamStatus } from "@/lib/logs/use-log-stream";
import { useCurrentResource } from "@/lib/use-current-resource";

const STATUS_LABEL: Record<LogStreamStatus, string> = {
  connecting: "Connecting",
  open: "Live",
  closed: "Reconnecting",
  error: "Reconnecting",
};

export function LogsPage() {
  const resource = useCurrentResource();
  const { name, error, isLoading, refetch } = resource;

  if (!name) {
    return (
      <LoadState
        label="Loading logs…"
        error={
          error ? getErrorMessage(error) : isLoading ? undefined : "We couldn't find those logs."
        }
        onRetry={() => refetch()}
      />
    );
  }

  return (
    <LogStream
      key={resource.logsPath}
      name={name}
      path={resource.logsPath}
      isDatabase={resource.isDatabase}
    />
  );
}

type LogStreamProps = { name: string; path: string; isDatabase: boolean };

function LogStream({ name, path, isDatabase }: LogStreamProps) {
  const { lines, status, clear, firstLineNumber } = useLogStream(path, isDatabase);
  const [autoscroll, setAutoscroll] = useState(true);
  const [filter, setFilter] = useState("");

  const shown = useMemo(() => {
    const term = filter.trim().toLowerCase();
    const numbered = lines.map((text, i) => ({ number: firstLineNumber + i, text }));
    return term ? numbered.filter((line) => line.text.toLowerCase().includes(term)) : numbered;
  }, [lines, firstLineNumber, filter]);

  const text = () => shown.map((line) => line.text).join("\n");

  function download() {
    const url = URL.createObjectURL(new Blob([text()], { type: "text/plain" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = `${name}-logs.txt`;
    a.click();
    URL.revokeObjectURL(url);
  }

  return (
    <main className="mx-auto flex h-[calc(100dvh-57px)] max-w-4xl flex-col px-4 pt-10 sm:px-6 lg:px-8">
      <div className="flex items-baseline justify-between gap-4">
        <h1 className="min-w-0 truncate text-2xl font-semibold tracking-tight">{name} logs</h1>
        <span
          role="status"
          className="flex shrink-0 items-center gap-1.5 text-sm text-[var(--color-text-muted)]"
        >
          <StatusDot status={status === "open" ? "running" : "other"} />
          {STATUS_LABEL[status]}
        </span>
      </div>

      <div className="flex flex-wrap items-center gap-2 border-b border-[var(--color-border)] py-4">
        <Input
          type="search"
          aria-label="Filter logs"
          placeholder="Filter"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          className="h-9 py-0 text-sm sm:w-auto sm:flex-1"
        />
        <Button variant="ghost" size="sm" disabled={!shown.length} onClick={() => navigator.clipboard.writeText(text())}>
          Copy
        </Button>
        <Button variant="ghost" size="sm" disabled={!shown.length} onClick={download}>
          Download
        </Button>
        <Button variant="ghost" size="sm" disabled={!lines.length} onClick={clear}>
          Clear
        </Button>
      </div>

      <LogViewer
        lines={shown}
        emptyText={
          lines.length > 0
            ? "No lines match that filter."
            : status === "open"
              ? "No output yet."
              : status === "connecting"
                ? "Connecting…"
                : "Couldn't reach the log stream. Retrying…"
        }
        autoscroll={autoscroll}
        onAutoscrollChange={setAutoscroll}
      />
    </main>
  );
}

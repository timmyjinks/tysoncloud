import { useState } from "react";
import { X } from "lucide-react";
import type { LogStreamStatus } from "@/lib/logs/use-log-stream";
import { LogViewer } from "@/components/log-viewer";
import { StatusDot } from "@/components/status-dot";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

type LogsDrawerProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  serviceName: string;
  lines: string[];
  status: LogStreamStatus;
  clear: () => void;
  firstLineNumber: number;
};

const STATUS_LABEL: Record<LogStreamStatus, string> = {
  connecting: "connecting",
  open: "live",
  closed: "reconnecting",
  error: "error",
};

export function LogsDrawer({ open, onOpenChange, serviceName, lines, status, clear, firstLineNumber }: LogsDrawerProps) {
  const [autoscroll, setAutoscroll] = useState(true);

  function handleCopy() {
    navigator.clipboard.writeText(lines.join("\n"));
  }

  function handleDownload() {
    const blob = new Blob([lines.join("\n")], { type: "text/plain" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `${serviceName}-logs.txt`;
    a.click();
    URL.revokeObjectURL(url);
  }

  return (
    <>
      <div
        className={cn(
          "fixed inset-0 z-40 bg-black/60 transition-opacity",
          open ? "opacity-100" : "pointer-events-none opacity-0",
        )}
        onClick={() => onOpenChange(false)}
        aria-hidden
      />

      <div
        className={cn(
          "fixed inset-y-0 right-0 z-50 flex w-full max-w-2xl flex-col border-l border-[var(--color-border)] bg-[var(--color-bg)] transition-transform duration-200",
          open ? "translate-x-0" : "translate-x-full",
        )}
        role="dialog"
        aria-label={`${serviceName} logs`}
      >
        <div className="flex items-center justify-between gap-4 px-5 pt-4">
          <h2 className="min-w-0 truncate font-medium">{serviceName} logs</h2>
          <div className="flex shrink-0 items-center gap-4">
            <span className="flex items-center gap-1.5 text-sm text-[var(--color-text-faint)]">
              <StatusDot status={status === "open" ? "running" : "other"} />
              {STATUS_LABEL[status]}
            </span>
            <button
              type="button"
              onClick={() => onOpenChange(false)}
              aria-label="Close logs"
              className="cursor-pointer text-[var(--color-text-faint)] hover:text-[var(--color-text)]"
            >
              <X className="h-5 w-5" />
            </button>
          </div>
        </div>

        <div className="flex flex-wrap items-center border-b border-[var(--color-border)] px-2 py-2">
          <Button variant="ghost" size="sm" onClick={() => setAutoscroll((v) => !v)}>
            Autoscroll {autoscroll ? "on" : "off"}
          </Button>
          <Button variant="ghost" size="sm" onClick={handleCopy}>
            Copy
          </Button>
          <Button variant="ghost" size="sm" onClick={handleDownload}>
            Download
          </Button>
          <Button variant="ghost" size="sm" onClick={clear}>
            Clear
          </Button>
        </div>

        <LogViewer
          lines={lines}
          status={status}
          firstLineNumber={firstLineNumber}
          autoscroll={autoscroll}
          onAutoscrollChange={setAutoscroll}
        />
      </div>
    </>
  );
}

import { useEffect, useRef } from "react";
import { ArrowDown } from "lucide-react";

type LogViewerProps = {
  lines: { number: number; text: string }[];
  emptyText: string;
  autoscroll: boolean;
  onAutoscrollChange: (value: boolean) => void;
};

export function LogViewer({
  lines,
  emptyText,
  autoscroll,
  onAutoscrollChange,
}: LogViewerProps) {
  const scrollRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!autoscroll) return;
    const el = scrollRef.current;
    if (!el) return;
    el.scrollTop = el.scrollHeight;
  }, [lines, autoscroll]);

  function handleScroll() {
    const el = scrollRef.current;
    if (!el) return;
    const distanceFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    const atBottom = distanceFromBottom < 40;
    if (atBottom !== autoscroll) onAutoscrollChange(atBottom);
  }

  return (
    <div className="relative flex min-h-0 flex-1 flex-col">
      <div
        ref={scrollRef}
        role="log"
        aria-label="Log output"
        aria-live="off"
        tabIndex={0}
        onScroll={handleScroll}
        className="min-h-0 flex-1 overflow-y-auto py-4 font-mono text-sm leading-relaxed text-[var(--color-text-muted)]"
      >
        {lines.length === 0 ? (
          <p className="text-[var(--color-text-faint)]">{emptyText}</p>
        ) : (
          lines.map((line) => (
            <div key={line.number} className="whitespace-pre-wrap wrap-anywhere">
              <span className="mr-3 select-none text-[var(--color-text-faint)]">
                {String(line.number).padStart(4, "0")}
              </span>
              {line.text || "\u00A0"}
            </div>
          ))
        )}
      </div>

      {!autoscroll && (
        <button
          onClick={() => onAutoscrollChange(true)}
          className="absolute bottom-4 left-1/2 flex -translate-x-1/2 items-center gap-1.5 rounded-full border border-[var(--color-border-strong)] bg-[var(--color-surface-2)] px-3 py-1.5 text-xs font-mono text-[var(--color-text)] shadow-lg hover:bg-[var(--color-surface-hover)]"
        >
          <ArrowDown className="h-3 w-3" />
          Jump to latest
        </button>
      )}
    </div>
  );
}

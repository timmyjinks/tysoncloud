import { cn } from "@/lib/utils";

function classify(status: string): { label: string; tone: "good" | "bad" | "warn" } {
  const normalized = status.toLowerCase();
  if (normalized === "running") return { label: "Live", tone: "good" };
  if (normalized.includes("fail") || normalized.includes("error")) {
    return { label: "Failed", tone: "bad" };
  }
  return { label: status || "Deploying", tone: "warn" };
}

export function StatusPill({ status, className }: { status: string; className?: string }) {
  const { label, tone } = classify(status);
  return (
    <span
      className={cn(
        "capitalize",
        tone === "good" && "text-[var(--color-good)]",
        tone === "bad" && "text-[var(--color-bad)]",
        tone === "warn" && "text-[var(--color-warn)]",
        className,
      )}
    >
      {label}
    </span>
  );
}

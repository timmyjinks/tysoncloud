import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

type ErrorBannerProps = {
  message: string;
  onRetry?: () => void;
  retryLabel?: string;
  className?: string;
  children?: ReactNode;
};

export function ErrorBanner({
  message,
  onRetry,
  retryLabel = "Try again",
  className,
  children,
}: ErrorBannerProps) {
  return (
    <div
      role="alert"
      className={cn(
        "border-l-2 border-[var(--color-bad)] pl-3 text-left text-sm text-[var(--color-bad)]",
        className,
      )}
    >
      <p>{message}</p>
      {children && <div className="mt-2">{children}</div>}
      {onRetry && (
        <button
          type="button"
          onClick={onRetry}
          className="mt-1 cursor-pointer text-[var(--color-text)] underline underline-offset-4 hover:text-[var(--color-accent)]"
        >
          {retryLabel}
        </button>
      )}
    </div>
  );
}

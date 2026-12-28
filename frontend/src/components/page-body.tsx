import type { ReactNode } from "react";
import { ErrorBanner } from "@/components/error-banner";

export function PageBody({ children }: { children: ReactNode }) {
  return <main className="mx-auto max-w-4xl px-4 py-10 sm:px-6 lg:px-8">{children}</main>;
}

type LoadStateProps = {
  label: string;
  error?: string;
  onRetry: () => void;
};

export function LoadState({ label, error, onRetry }: LoadStateProps) {
  return (
    <PageBody>
      {error ? (
        <ErrorBanner message={error} onRetry={onRetry} retryLabel="Retry" />
      ) : (
        <p className="text-[var(--color-text-faint)]">{label}</p>
      )}
    </PageBody>
  );
}

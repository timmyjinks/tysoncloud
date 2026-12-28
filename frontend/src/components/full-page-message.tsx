import type { ReactNode } from "react";

export function FullPageMessage({ children }: { children: ReactNode }) {
  return (
    <main className="flex min-h-screen items-center justify-center px-4">
      <div className="max-w-md text-center text-[var(--color-text-muted)]">{children}</div>
    </main>
  );
}

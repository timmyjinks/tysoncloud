import type { ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { SITE_NAME } from "@/lib/site";

export function AuthLayout({ children }: { children: ReactNode }) {
  return (
    <main className="flex min-h-screen flex-col items-center justify-center gap-6 px-4 py-10">
      <Link to="/" className="font-semibold hover:text-[var(--color-accent)]">
        {SITE_NAME}
      </Link>
      {children}
    </main>
  );
}

import {
  HeadContent,
  Link,
  Scripts,
  createRootRoute,
  type ErrorComponentProps,
} from "@tanstack/react-router";
import type { ReactNode } from "react";
import { FullPageMessage } from "@/components/full-page-message";
import { SITE_NAME } from "@/lib/site";
import "../app.css";

export const Route = createRootRoute({
  ssr: true,
  head: () => ({
    meta: [
      { charSet: "utf-8" },
      { name: "viewport", content: "width=device-width, initial-scale=1" },
      { title: SITE_NAME },
      { name: "theme-color", content: "#0d0d0d" },
    ],
    links: [{ rel: "icon", type: "image/svg+xml", href: "/favicon.svg" }],
  }),
  shellComponent: RootDocument,
  errorComponent: RootError,
  notFoundComponent: NotFound,
});

function RootDocument({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <head>
        <HeadContent />
      </head>
      <body>
        {children}
        <Scripts />
      </body>
    </html>
  );
}

function RootError({ error }: ErrorComponentProps) {
  return (
    <FullPageMessage>
      <p role="alert">
        {error instanceof Error ? error.message : "Something unexpected went wrong."}
      </p>
    </FullPageMessage>
  );
}

function NotFound() {
  return (
    <FullPageMessage>
      <h1 className="text-xl font-semibold text-[var(--color-text)]">Page not found</h1>
      <p className="mt-2">
        <Link to="/" className="underline underline-offset-4 hover:text-[var(--color-accent)]">
          Go to the homepage
        </Link>
      </p>
    </FullPageMessage>
  );
}

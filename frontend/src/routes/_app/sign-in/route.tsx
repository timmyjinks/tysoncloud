import { createFileRoute, Outlet, redirect } from "@tanstack/react-router";
import { safeRedirectTarget } from "@/lib/safe-redirect";
import { pageHead } from "@/lib/site";

type SignInSearch = { redirect?: string };

export const Route = createFileRoute("/_app/sign-in")({
  validateSearch: (search: Record<string, unknown>): SignInSearch => ({
    redirect: typeof search.redirect === "string" ? search.redirect : undefined,
  }),
  beforeLoad: ({ context, search }) => {
    if (context.auth?.isSignedIn) {
      throw redirect({ to: safeRedirectTarget(search.redirect) });
    }
  },
  head: pageHead("Sign in"),
  component: Outlet,
});

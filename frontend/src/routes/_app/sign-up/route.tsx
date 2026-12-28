import { createFileRoute, Outlet, redirect } from "@tanstack/react-router";
import { safeRedirectTarget } from "@/lib/safe-redirect";
import { pageHead } from "@/lib/site";

type SignUpSearch = { redirect?: string };

export const Route = createFileRoute("/_app/sign-up")({
  validateSearch: (search: Record<string, unknown>): SignUpSearch => ({
    redirect: typeof search.redirect === "string" ? search.redirect : undefined,
  }),
  beforeLoad: ({ context, search }) => {
    if (context.auth?.isSignedIn) {
      throw redirect({ to: safeRedirectTarget(search.redirect) });
    }
  },
  head: pageHead("Sign up"),
  component: Outlet,
});

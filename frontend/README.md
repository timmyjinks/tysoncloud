# TYSONCLOUD frontend

TanStack Start + Clerk auth, talking to the Go backend.

The landing page (`src/routes/index.tsx`) is server-rendered and loads no Clerk
code, so crawlers get its full HTML. Everything under the pathless
`src/routes/_app/` layout is client-rendered and `noindex`; that layout owns the
runtime env, Clerk and TanStack Query providers.

## Design direction

As little as possible: one column, system fonts, text and hairlines instead of
cards and icons.

- Tokens live in `src/app.css`.
- Red `#ff4433` is for actions and errors only. Links are underlined.
- Green and amber are for infra state only.
- Monospace is for values people copy: IDs, ports, domains, env vars.

`src/lib/site.ts` holds the public URL. Change it together with
`public/robots.txt` and `public/sitemap.xml`.

## Getting started

```bash
pnpm install
cp .env.example .env.local   # fill in VITE_CLERK_PUBLISHABLE_KEY, VITE_API_URL
pnpm dev
```

`pnpm dev` / `pnpm build` run the TanStack Router Vite plugin, which
generates `src/routeTree.gen.ts` from the files in `src/routes/`. Commit it, but
don't edit it by hand: `tsc` runs before Vite in `pnpm build` and needs it current.

## Structure

```
src/
  routes/            file-based routes (see implementation plan §5)
  lib/api/           fetch client + typed query/mutation hooks per resource
  components/        app header, resource rows, dialogs, log drawer
  components/ui/     shadcn-style primitives, restyled to the token system
  app.css            design tokens + global styles
```

## Clerk integration notes

- `sign-in`/`sign-up` are directories, not single files: a `route.tsx`
  layout (owns the auth guard + the `redirect` search param), an
  `index.tsx` (bare `/sign-in`), and a `$.tsx` splat (`/sign-in/*`) that
  catches Clerk's own sub-steps — `factor-one`, `reset-password`,
  `sso-callback`, etc. Clerk reads the URL itself to know which step to
  render, so the splat just needs to mount the same `<SignIn/>`.
- App routes render inside `<ClerkLoaded>` in `_app/route.tsx`. `beforeLoad`
  guards read `context.auth`, which is `null` until Clerk has loaded; the layout
  then re-runs them.
- `ClerkProvider` gets `routerPush`/`routerReplace` wired to
  `router.navigate` so Clerk's internal navigations use the SPA router
  instead of falling back to full `window.location` reloads.
- If `/dashboard` or `/projects/*` redirect you to sign-in, they pass
  `?redirect=<original path>`; sign-in/sign-up read that back out
  (`safeRedirectTarget` in `lib/safe-redirect.ts`, which also guards
  against an open-redirect via a crafted `redirect` param) and send you
  back there after auth instead of always landing on `/dashboard`.

## Known gaps / next steps

This scaffold covers the SPA itself. Still open, per the implementation plan:

- **Backend**: Clerk auth middleware, database client, CORS
  middleware, `ServiceResponse` field-completeness fix, `/logs` route
  cleanup — none of that is in this repo.
- **`user_id` column type**: if `projects.user_id` (and any RPC `p_user_id`
  params) are still Postgres `uuid`, they need to move to `text` before
  Clerk's string user IDs will write/read correctly. Needs the actual
  schema/RPC SQL to do precisely.
- **Volumes**: `useVolume` treats a 404 from `GET /services/{id}/volumes`
  as "no volume attached" — confirm that's actually what the backend
  returns for a service with none, rather than some other error shape.
- **Websocket build logs**: intentionally deferred (per the plan) — forms
  currently just show a pending/loading state on the submit button via
  React Query's `isPending`, no live log stream.

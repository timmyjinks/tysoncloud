# AGENTS.md

Guidance for AI coding agents working in this repo. See `README.md` for the product overview, architecture diagram and API table.

## What this is

TYSONCLOUD is a self-hosted deploy platform. A user pushes a Docker image or connects a GitHub repo and gets a running Kubernetes service with a public domain and TLS, managed Postgres (CloudNativePG) and persistent volumes.

## Layout

| Path | What lives there |
|------|------------------|
| `backend/` | Go API (module `github.com/timmyjinks/tysoncloud`) |
| `backend/cmd/deploy/` | Entrypoint and distroless Dockerfile |
| `backend/server/` | HTTP handlers, routing (`route.go`), Clerk auth, authz, CORS, rate limiting, websockets, GitHub webhooks |
| `backend/store/` | Postgres persistence over pgx (Neon in production), one file per table |
| `backend/kubernetes/` | client-go wrappers: deployments, services, HTTPRoutes, quotas, network policy, volumes, CNPG databases |
| `backend/deploy/` | Orchestrates store + kubernetes to deploy projects, services, databases and volumes |
| `backend/github/` | GitHub App integration and image builds (BuildKit) |
| `backend/registry/` | Picks and deletes unused images in the build registry. `backend/cmd/registry-cleanup/` runs it as a CronJob from the backend image |
| `backend/config/` | Env-var config and defaults |
| `frontend/` | TanStack Start/Router SPA (React 19, Vite, Tailwind 4, TanStack Query, Clerk) |
| `frontend/src/routes/` | File-based routes; `src/routeTree.gen.ts` is generated, never edit it by hand |
| `frontend/src/lib/api/` | Backend API client |
| `db/migrations/` | dbmate SQL migrations, the source of truth for the database schema |
| `infra/k8s/` | Cluster manifests (cert-manager, CNPG, MetalLB, NGINX Gateway Fabric, `tc-system`) |
| `infra/caddy/` | Caddy reverse-proxy config |

## Commands

Backend (run from `backend/`):

```bash
go vet ./...
go test -race -count=1 ./...   # same as CI
go run ./cmd/deploy            # API on :8080
```

Frontend (run from `frontend/`, pnpm only):

```bash
pnpm install
pnpm lint
pnpm build    # tsc -b && vite build
pnpm dev      # http://localhost:3000
```

Full local stack, including BuildKit and a local registry: `docker compose up --build` from the repo root. It needs a root `.env` (see `README.md`).

Git hooks (once per clone): `brew install lefthook gitleaks && lefthook install`. Pre-commit scans staged changes for secrets and vets Go; pre-push runs `govulncheck`. CI runs the same checks in `security.yaml`, so skipping a hook only delays the failure. A reviewed false positive goes in `.gitleaks.toml` as an allowlist scoped to its file and exact value.

Migrations: `dbmate --no-dump-schema up` applies `db/migrations/` to `$DATABASE_URL`. CI applies them to a fresh Postgres container and then runs the store integration tests against it (`TEST_DATABASE_URL`), so a new migration has to apply cleanly from scratch. Use Neon's direct (non-pooled) connection string for migrations.

## Conventions

- **Worktrees:** the repo is checked out as `main/` plus one sibling worktree per change. Never edit `main/` directly. Make each change on its own branch and worktree, cut from the latest `origin/main`.
- **Stacked PRs:** use the `gh stack` extension for stacks. Use one worktree per stack, not one per branch.
- **Commits:** conventional commits (`feat:`, `fix:`, `refactor:`, `chore:`, `fix(security):` and so on). Commit, push or open PRs only when asked.
- **Image tags:** `chore: update image tags ... [skip ci]` commits are made by CI. Don't bump image tags in `infra/` by hand.
- **Comments:** don't add code comments unless the code can't be understood without one or the user asks for them. This includes YAML, SQL and Dockerfiles.
- **CI:** keep workflows simple, with a plain `on: push` trigger and no path or branch filters.
- **Auth:** every route except the websockets goes through `RequireAuth` (`backend/server/auth.go`). The proxy, shell and database logs websockets go through `RequireSocketAuth`, and the service logs websockets call `verifyToken`, both from the same file. All of them accept Clerk session tokens, plus OAuth access tokens issued to the CLI's client (`CLERK_OAUTH_CLIENT_ID`). Don't call Clerk's `jwt.Verify` directly: it accepts tokens from any OAuth app on the Clerk instance. Project-scoped routes must also go through `RequireProjectOwner` (`backend/server/authz.go`). Handlers rely on that check before they touch the Kubernetes namespace named by `{project_id}`.
- **Schema changes:** add a new timestamped file in `db/migrations/` (`dbmate new <name>`), never edit an existing one. Update the matching struct, its `db` tags and its column list in `backend/store/` to match.
- **Domains:** hostnames live only in `public_domains`. Each service table references its row through a `domain_id` foreign key, and the create/update functions write it. `s.public_domain` / `g.public_domain` in the store's column lists call the stable `public_domain(services)` / `public_domain(github_services)` functions, which can't see a domain row written earlier in the same statement, so re-read a service by id after calling a function that changes its domain.
- **Private services:** `is_public = false` means a service has no HTTPRoute; its `public_domains` row stays reserved. `deploy.CreateService` takes a `Visibility` that reads the current row, so always pass one backed by the store and never a value captured before a build. `SyncRoute` is the only place that creates routes.
- **Redeploys:** a working version must not stop before its replacement can start. Services without a volume roll over with a drain. Services with one use `Recreate`, since two pods must never share a volume, so `UpdateService` first pulls the image to the node with a short-lived pod (`kubernetes/pull.go`). Never give that pod the `app` label: it selects the pods that get traffic and that `tysoncloud-status` watches.
- **Registry cleanup:** the `registry-cleanup` CronJob only reports unless `REGISTRY_CLEANUP_DELETE` is `true` in `infra/k8s/tc-system/tysoncloud-backend.yaml`. Anything new that stores or runs a build registry image must be counted by `ImagesInUse` (`backend/kubernetes/images.go`) or `GetServiceImages` (`backend/store/registry.go`), or its image can be deleted. Garbage collection only runs while the registry starts, before it accepts connections.
- **Secrets:** commit Kubernetes Secrets only as SOPS-encrypted `*.sops.yaml` files under `infra/k8s/` (rules in `.sops.yaml`, decrypted by Flux). Never commit a plaintext Secret or an age private key.
- **Errors:** return errors through `writeError` (`backend/server/errors.go`) with a public message plus the internal error. The internal error is logged, and on 5xx a cause from `extractCause` is added to the message, so don't wrap secrets or internal details into errors that can reach a 5xx.
- **Cluster troubleshooting:** use the `tysoncloud-readonly` kube context (ServiceAccount `tc-system/claude`, bound by `infra/k8s/tc-readonly/`). It can read workloads, logs and events in `tc-system`, `tc-preview` and `tc-build`, but not Secrets or any other namespace.
- **Tests:** put Go tests next to the code they cover (`*_test.go`). Run the race-enabled test command before you call backend work done.

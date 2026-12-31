# TYSONCLOUD

> Push a Docker image, get a running service with a public domain + TLS, managed Postgres, and persistent volumes without managing servers.

TYSONCLOUD is a self-hosted deploy platform inspired by Railway and Render. Create a project, deploy containerized services and CloudNativePG-backed databases, attach volumes, and expose custom domains all through a single API and dashboard.

Live: **https://tysoncloud.tysonjenkins.dev**

---

## Features

- **Projects & Services** - Group deployments into projects; each service is a Kubernetes `Deployment` + `Service` driven by a user-provided Docker image.
- **Managed Postgres** - One-click databases via [CloudNativePG](https://cloudnative-pg.io/), scoped to a project.
- **Persistent Volumes** - Attach storage to services.
- **Custom Domains** - Automatic TLS via [cert-manager](https://cert-manager.io/) + [NGINX Gateway Fabric](https://github.com/nginx/nginx-gateway-fabric) / Gateway API; Cloudflare DNS integration.
- **Auth** - [Clerk](https://clerk.com/) on both frontend and backend (header-based auth via `clerk-sdk-go`).
- **WebSocket build logs** - Stream deploy logs to the dashboard.

---

## Architecture

```
                ┌─────────────┐
                │   Frontend  │  Vite + React + TanStack Router + Clerk
                │  (port 3000)│
                └──────┬──────┘
                       │  VITE_API_URL
                       ▼
                ┌─────────────┐      ┌──────────┐      ┌──────────────┐
                │   Backend   │─────▶│   Neon   │      │  Kubernetes  │
                │ (Go / :8080)│      │(Postgres)│      │  (CNPG, GW   │
                │  gorilla/mux│◀─────│          │      │   API, cert- │
                └─────────────┘      └──────────┘      │   manager)   │
                       │                               └──────────────┘
                       └────────── Cloudflare (DNS) ──────────┘
```

**Repo layout:**

```
.
├── backend/            Go API (cmd/deploy, server/, store/, kubernetes/, deploy/, db/, config/)
│   ├── cmd/deploy/     Entrypoint + Dockerfile (distroless)
│   ├── server/         HTTP handlers, routing, Clerk + CORS middleware
│   ├── store/          Postgres persistence layer (pgx)
│   └── kubernetes/     k8s client deployments, services, Gateway API routes
├── frontend/           TanStack Router SPA (Vite, React 19, Tailwind CSS 4, Clerk)
│   └── src/routes/     File-based routes → src/routeTree.gen.ts (generated)
├── infra/
│   ├── k8s/            Cluster manifests (CNPG, MetalLB, NGINX Gateway, cert-manager, tc-system)
│   └── caddy/          Caddy reverse-proxy config
├── docker-compose.yaml Local dev stack (backend + frontend)
└── .github/workflows/  CI build & push images to GHCR
```

---

## Tech Stack

| Layer    | Stack |
|----------|-------|
| Frontend | React 19, TanStack Router, TanStack Query, Vite 6, Tailwind CSS 4, Clerk React |
| Backend  | Go 1.26, gorilla/mux, gorilla/websocket, clerk-sdk-go, pgx (Neon Postgres), client-go / Gateway API, Cloudflare Go SDK |
| Infra    | Kubernetes, CloudNativePG, MetalLB, NGINX Gateway Fabric, cert-manager, Caddy, GHCR, GitHub Actions |

---

## Prerequisites

- Go 1.26+
- Node.js 18+ with [pnpm](https://pnpm.io/) (or npm)
- Docker & Docker Compose (for local stack)
- A Postgres database ([Neon](https://neon.com) in production) and [dbmate](https://github.com/amacneil/dbmate) for migrations
- A Clerk application (publishable + secret key)
- A Kubernetes cluster + `~/.kube/config` (for full deploy; not required for API-only local dev)
- Cloudflare account (for custom domains / DNS)

---

## Quick Start

### 1. Clone

```bash
git clone https://github.com/timmyjinks/tysoncloud.git
cd tysoncloud
```

### 2. Environment

Create a root `.env` (used by `docker-compose.yaml` and the backend):

```bash
# Backend / shared
DATABASE_URL=postgresql://<user>:<password>@<host>/<db>?sslmode=require
CLERK_API_KEY=sk_test_...

# Frontend (also create frontend/.env.local for local Vite dev)
VITE_CLERK_PUBLISHABLE_KEY=pk_test_...
VITE_API_URL=http://localhost:8080
```

See `frontend/.env.example` for the frontend variables.

Backend config defaults (`backend/config/config.go:30`): `ADDR=:8080`, `KUBECONFIG=~/.kube/config`. `CLUSTER_IP` is unset by default: the backend reads the Kubernetes API server address for database network policies from the `default/kubernetes` EndpointSlice. Setting it overrides that address (port 6443). `ALLOWED_ORIGINS` defaults to the production frontends only; set `ALLOWED_ORIGINS=http://localhost:3000` for local dev (Docker Compose already does).

### 3. Run with Docker Compose

```bash
docker compose up --build
```

- Frontend: http://localhost:3000
- Backend: http://localhost:8080

### 4. Run services individually

**Backend:**

```bash
dbmate --no-dump-schema up   # applies db/migrations to $DATABASE_URL
cd backend
go mod download
go run ./cmd/deploy
```

**Frontend:**

```bash
cd frontend
pnpm install
cp .env.example .env.local   # fill in VITE_CLERK_PUBLISHABLE_KEY, VITE_API_URL
pnpm dev                     # http://localhost:3000
pnpm build && pnpm preview   # production preview
```

`pnpm dev` / `pnpm build` generate `src/routeTree.gen.ts` from `src/routes/` via the TanStack Router Vite plugin do not edit it by hand.

---

## API Overview

All routes except the WebSockets (`.../logs`, `.../proxy` and `.../shell`) require a `Authorization: Bearer <Clerk JWT>` header (enforced by `RequireAuth` in `backend/server/auth.go`). The WebSockets take the same token as a subprotocol: `Sec-WebSocket-Protocol: bearer, <Clerk JWT>`. The token is a Clerk session token, or an OAuth access token from the `tysoncloud` CLI when `CLERK_OAUTH_CLIENT_ID` is set to its client ID.

| Method | Path | Description |
|--------|------|-------------|
| GET | `/features` | Options this API supports, for clients to check before using one |
| GET/POST | `/projects` | List / create projects |
| GET | `/services` | Every Docker service, GitHub service and database you own, in one list, each with its `kind`, project and environment. `?kind=docker`, `github` or `database` and `?environment=<name or id>` narrow it |
| GET | `/environments` | Every environment you own, previews included, each with its project |
| GET/PUT/DELETE | `/projects/{project_id}` | Read / update / delete project. `GET` with `?include=environments,services` adds either list to the project; `services` has the Docker services, GitHub services and databases of every environment, told apart by `kind`, or of one with `?environment=<name or id>` |
| POST | `/projects/{project_id}/config` | Create the services, volumes and databases in a TOML config (creates only; services take `env`, `domain` and `public`) |
| GET/POST | `/projects/{project_id}/docker_services` | List / create Docker services; `"public": false` leaves out the public domain |
| PUT/DELETE | `/projects/{project_id}/docker_services/{service_id}` | Update / delete Docker service |
| GET | `/docker_services/{service_id}` | Get Docker service |
| DELETE | `/projects/{project_id}/docker_services` | Bulk delete Docker services |
| GET | `/projects/{project_id}/docker_services/{service_id}/logs` | WebSocket build or container logs, with the reason when the container is down (also under `github_services` and preview environment services); `?previous=true` sends the output from before the last stop |
| GET | `/projects/{project_id}/docker_services/{service_id}/proxy` | WebSocket tunnel to the service's port (also under `github_services`) |
| GET | `/projects/{project_id}/docker_services/{service_id}/shell` | WebSocket shell in the running container (also under `github_services`) |
| GET | `/docker_services/{service_id}/volumes` | Get volume |
| POST/DELETE | `/projects/{project_id}/docker_services/{service_id}/volumes` | Create / delete volume |
| GET/POST | `/projects/{project_id}/databases` | List / create databases |
| GET/PUT/DELETE | `/projects/{project_id}/databases/{database_id}` | Database CRUD |
| GET | `/projects/{project_id}/databases/{database_id}/logs` | WebSocket database logs, or why it isn't running yet |
| GET | `/projects/{project_id}/databases/{database_id}/proxy` | WebSocket tunnel to the database (used by `tysoncloud databases proxy`) |
| GET | `/databases/{database_id}` | Get database |
| GET | `/databases/{database_id}/usage` | Data and WAL size in bytes, from CloudNativePG's metrics port (9187). `{"available":false}` if it can't be read. Service volumes have no usage yet |
| DELETE | `/projects/{project_id}/databases` | Bulk delete databases |

`/docker_services` was `/services` before. Every Docker service route still answers under the old path for older clients, but that path is deprecated.

Databases are returned with a `status` read from the cluster (`running`, `pending`, `failed`, or `unknown` when the cluster can't be reached) and, unless healthy, a `status_reason`. Database logs leave out the SQL of logged statements and redact passwords.

A database storage increase is saved, but its existing volume isn't resized: `local-path`, the default StorageClass, can't expand one and doesn't enforce its size.

---

## Deployment

CI is defined in `.github/workflows/docker.yaml` on pushes to `main` (and manual dispatch) it builds and pushes multi-arch images to `ghcr.io/timmyjinks/tysoncloud-backend` and `ghcr.io/timmyjinks/tysoncloud-frontend` (tags via `docker/metadata-action`).

Kubernetes manifests live in `infra/k8s/` (per-component overlays for `cert-manager`, `cnpg-system`, `metallb-system`, `nginx-gateway`, `tc-system`, and cluster definitions in `infra/k8s/clusters/`).

### Secrets

Kubernetes Secrets are committed encrypted with [SOPS](https://github.com/getsops/sops) and [age](https://github.com/FiloSottile/age). Flux decrypts them in the cluster using the `sops-age` secret in `flux-system`. The `tc-system` and `tc-preview` Kustomizations have decryption enabled.

Name encrypted files `*.sops.yaml` under `infra/k8s/`. `.sops.yaml` then encrypts only their `data`/`stringData` values:

```bash
kubectl create secret generic tysoncloud-backend -n tc-system \
  --from-literal=CLERK_API_KEY=... --dry-run=client -o yaml \
  > infra/k8s/tc-system/tysoncloud-backend.sops.yaml
sops -e -i infra/k8s/tc-system/tysoncloud-backend.sops.yaml
sops infra/k8s/tc-system/tysoncloud-backend.sops.yaml   # edit later
```

To decrypt locally, add the age private key to `~/Library/Application Support/sops/age/keys.txt` (macOS) or `~/.config/sops/age/keys.txt` (Linux), or point `SOPS_AGE_KEY_FILE` at it.

---

## Contributing

Issues and pull requests are welcome. For local development, please run `pnpm lint` (frontend) and `go vet ./...` (backend) before submitting.

---

## License

No license file is currently present. All rights reserved unless a license is added.

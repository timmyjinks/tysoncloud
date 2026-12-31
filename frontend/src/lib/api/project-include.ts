import { api } from "./client";
import type { Database, Environment, GithubService, Project, Service } from "./types";

type ServiceLists = {
  docker: Service[];
  github: GithubService[];
  database: Database[];
};

type ServiceItem = { [K in keyof ServiceLists]: { kind: K } & ServiceLists[K][number] }[keyof ServiceLists];

type ProjectWithIncludes = Project & {
  environments?: Environment[];
  services?: ServiceItem[];
};

type Loaded = {
  project: Project;
  environments: Environment[];
  services: ServiceLists;
};

type Batch = {
  env?: string;
  lists: Set<keyof ServiceLists>;
  loaded: Promise<Loaded | null>;
};

const SERVICE_LIST_COUNT = 3;

const batchesThisTick = new Map<string, Batch>();

async function loadProject(projectId: string, env = "production"): Promise<Loaded | null> {
  const { environments, services, ...project } = await api.get<ProjectWithIncludes>(
    `/projects/${projectId}?include=environments,services&environment=${encodeURIComponent(env)}`,
  );
  if (!environments || !services) return null;
  return {
    project,
    environments,
    services: {
      docker: services.filter((service) => service.kind === "docker"),
      github: services.filter((service) => service.kind === "github"),
      database: services.filter((service) => service.kind === "database"),
    },
  };
}

function joinBatch(projectId: string): Batch {
  const current = batchesThisTick.get(projectId);
  if (current) return current;

  const batch: Batch = {
    lists: new Set(),
    loaded: Promise.resolve().then(() => {
      batchesThisTick.delete(projectId);
      if (batch.lists.size < SERVICE_LIST_COUNT) return null;
      return loadProject(projectId, batch.env).catch(() => null);
    }),
  };
  batchesThisTick.set(projectId, batch);
  return batch;
}

export async function loadProjectPart<P extends "project" | "environments">(
  projectId: string,
  part: P,
  loadSeparately: () => Promise<Loaded[P]>,
): Promise<Loaded[P]> {
  const loaded = await joinBatch(projectId).loaded;
  return loaded ? loaded[part] : loadSeparately();
}

export async function loadServiceList<K extends keyof ServiceLists>(
  projectId: string,
  env: string | undefined,
  kind: K,
  loadSeparately: () => Promise<ServiceLists[K]>,
): Promise<ServiceLists[K]> {
  const batch = joinBatch(projectId);
  if (batch.lists.size === 0) batch.env = env;
  if (batch.env !== env) return loadSeparately();
  batch.lists.add(kind);

  const loaded = await batch.loaded;
  return loaded ? loaded.services[kind] : loadSeparately();
}

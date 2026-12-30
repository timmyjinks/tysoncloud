import { api, environmentQuery } from "./client";
import type { Database, Environment, GithubService, Project, Service } from "./types";

type ResourceLists = {
  services: Service[];
  github_services: GithubService[];
  databases: Database[];
};

type Overview = ResourceLists & {
  project: Project;
  environments: Environment[];
};

type Batch = {
  env?: string;
  lists: Set<keyof ResourceLists>;
  overview: Promise<Overview | null>;
};

const RESOURCE_LIST_COUNT = 3;

const batchesThisTick = new Map<string, Batch>();

function joinBatch(projectId: string): Batch {
  const current = batchesThisTick.get(projectId);
  if (current) return current;

  const batch: Batch = {
    lists: new Set(),
    overview: Promise.resolve().then(() => {
      batchesThisTick.delete(projectId);
      if (batch.lists.size < RESOURCE_LIST_COUNT) return null;
      return api
        .get<Overview>(`/projects/${projectId}/overview${environmentQuery(batch.env)}`)
        .catch(() => null);
    }),
  };
  batchesThisTick.set(projectId, batch);
  return batch;
}

export async function loadProjectPart<P extends "project" | "environments">(
  projectId: string,
  part: P,
  loadSeparately: () => Promise<Overview[P]>,
): Promise<Overview[P]> {
  const overview = await joinBatch(projectId).overview;
  return overview ? overview[part] : loadSeparately();
}

export async function loadResourceList<L extends keyof ResourceLists>(
  projectId: string,
  env: string | undefined,
  list: L,
  loadSeparately: () => Promise<ResourceLists[L]>,
): Promise<ResourceLists[L]> {
  const batch = joinBatch(projectId);
  if (batch.lists.size === 0) batch.env = env;
  if (batch.env !== env) return loadSeparately();
  batch.lists.add(list);

  const overview = await batch.overview;
  return overview ? overview[list] : loadSeparately();
}

type WithStatus = { id: string; status?: string };

type StatusQuery = {
  state: {
    data: WithStatus | WithStatus[] | undefined;
    dataUpdatedAt: number;
    isInvalidated: boolean;
    status: string;
  };
};

const IN_PROGRESS = new Set<string | undefined>(["building", "deploying"]);
const WAITING = new Set<string | undefined>(["pending", "unknown"]);

const FAST_INTERVAL = 5_000;
const SLOW_INTERVAL = 30_000;
const SLOW_AFTER = 2 * 60_000;

const waitingSinceByQuery = new WeakMap<StatusQuery, Map<string, number>>();

export function refetchWhileUnsettled(
  query: StatusQuery,
  data = query.state.data,
): number | false {
  const { dataUpdatedAt, isInvalidated, status } = query.state;
  const items = Array.isArray(data) ? data : data ? [data] : [];

  const changedByUser = isInvalidated && status !== "error";
  if (changedByUser) waitingSinceByQuery.delete(query);

  const previous = waitingSinceByQuery.get(query);
  const waitingSince = new Map(
    items
      .filter((item) => WAITING.has(item.status))
      .map((item) => [item.id, previous?.get(item.id) ?? dataUpdatedAt]),
  );
  if (!changedByUser) waitingSinceByQuery.set(query, waitingSince);

  if (items.some((item) => IN_PROGRESS.has(item.status))) return FAST_INTERVAL;
  if (waitingSince.size === 0) return false;
  const newest = Math.max(...waitingSince.values());
  return dataUpdatedAt - newest < SLOW_AFTER ? FAST_INTERVAL : SLOW_INTERVAL;
}

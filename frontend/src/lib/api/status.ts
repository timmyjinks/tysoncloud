type WithStatus = { status: string };

const UNSETTLED = new Set(["pending", "building", "deploying"]);

/** Polls while a rollout is in progress, since its status changes after the request returns. */
export function refetchWhileUnsettled(data: WithStatus | WithStatus[] | undefined): number | false {
  const items = Array.isArray(data) ? data : data ? [data] : [];
  return items.some((item) => UNSETTLED.has(item.status)) ? 5000 : false;
}

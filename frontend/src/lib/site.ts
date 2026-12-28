export const SITE_NAME = "TYSONCLOUD";
export const SITE_URL = "https://tysoncloud.tysonjenkins.dev";

export function pageHead(title: string) {
  return () => ({ meta: [{ title: `${title} · ${SITE_NAME}` }] });
}

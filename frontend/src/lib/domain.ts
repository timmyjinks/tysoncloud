export const DOMAIN_PREFIX = "tc-";
export const DOMAIN_SUFFIX = ".tysonjenkins.dev";

export function toSubdomain(raw: string): string | undefined {
  let value = raw.trim();
  if (!value) return undefined;
  if (value.startsWith(DOMAIN_PREFIX)) value = value.slice(DOMAIN_PREFIX.length);
  return value.split(".")[0]!;
}

export function savedSubdomain(publicDomain: string | undefined): string {
  const value = publicDomain?.trim() ?? "";
  return value.startsWith(DOMAIN_PREFIX) ? (toSubdomain(value) ?? "") : "";
}

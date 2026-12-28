import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import { DOMAIN_PREFIX, DOMAIN_SUFFIX, toSubdomain } from "@/lib/domain";

type DomainFieldProps = {
  isPublic: boolean;
  onPublicChange: (value: boolean) => void;
  domain: string;
  onDomainChange: (value: string) => void;
  hint: string;
};

export function DomainField({
  isPublic,
  onPublicChange,
  domain,
  onDomainChange,
  hint,
}: DomainFieldProps) {
  const subdomain = toSubdomain(domain);
  const rewritten = subdomain !== undefined && subdomain !== domain.trim();

  return (
    <>
      <div>
        <div className="flex items-center gap-3">
          <Checkbox
            id="public"
            checked={isPublic}
            onChange={(e) => onPublicChange(e.target.checked)}
            aria-describedby="public-help"
          />
          <Label htmlFor="public">Public domain</Label>
        </div>
        <p id="public-help" className="mt-1 text-sm text-[var(--color-text-faint)]">
          {isPublic
            ? "Anyone on the internet can reach this service."
            : "Not reachable from the internet. Its domain stays reserved for when you turn this back on."}
        </p>
      </div>

      {isPublic && (
        <div>
          <Label htmlFor="domain">Domain name</Label>
          <div className="mt-2 flex items-center rounded-md border border-[var(--color-border-strong)] px-3 font-mono text-[var(--color-text-faint)] focus-within:border-[var(--color-text)]">
            <span>{DOMAIN_PREFIX}</span>
            <input
              id="domain"
              value={domain}
              onChange={(e) => onDomainChange(e.target.value)}
              placeholder="my-app"
              aria-describedby="domain-help"
              className="min-w-0 flex-1 bg-transparent py-2 text-[var(--color-text)] placeholder-[var(--color-text-faint)] outline-none"
            />
            <span>{DOMAIN_SUFFIX}</span>
          </div>
          <p id="domain-help" className="mt-1 text-sm text-[var(--color-text-faint)]">
            {rewritten ? `Will be saved as ${DOMAIN_PREFIX}${subdomain}${DOMAIN_SUFFIX}.` : hint}
          </p>
        </div>
      )}
    </>
  );
}

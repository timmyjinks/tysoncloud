import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";

type PublicDomainFieldProps = {
  checked: boolean;
  onChange: (checked: boolean) => void;
};

export function PublicDomainField({ checked, onChange }: PublicDomainFieldProps) {
  return (
    <div>
      <div className="flex items-center gap-3">
        <Checkbox
          id="public"
          checked={checked}
          onChange={(e) => onChange(e.target.checked)}
          aria-describedby="public-help"
        />
        <Label htmlFor="public">Public domain</Label>
      </div>
      <p id="public-help" className="mt-1 text-xs text-[var(--color-text-muted)]">
        {checked
          ? "Anyone on the internet can reach this service."
          : "Not reachable from the internet. The domain below stays reserved for when you turn this back on."}
      </p>
    </div>
  );
}

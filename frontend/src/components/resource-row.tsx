import { Link } from "@tanstack/react-router";
import { MoreVertical, Pencil, Trash2 } from "lucide-react";
import { StatusPill } from "@/components/status-pill";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { DropdownMenu, DropdownMenuItem } from "@/components/ui/dropdown-menu";

type ResourceRowProps = {
  kind: string;
  name: string;
  status?: string;
  note?: string;
  domain: string;
  domainHref?: string;
  detailHref: string;
  onUpdate?: () => void;
  onDelete?: () => void;
  selected?: boolean;
  onToggleSelect?: () => void;
};

export function ResourceRow({
  kind,
  name,
  status,
  note,
  domain,
  domainHref,
  detailHref,
  onUpdate,
  onDelete,
  selected,
  onToggleSelect,
}: ResourceRowProps) {
  return (
    <li className="flex items-center gap-3 py-3">
      {onToggleSelect && (
        <Checkbox aria-label={`Select ${name}`} checked={selected} onChange={onToggleSelect} />
      )}

      <div className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-4 gap-y-0.5 sm:grid-cols-[minmax(0,2fr)_5rem_6rem_minmax(0,3fr)]">
        <Link
          to={detailHref}
          title={name}
          className="truncate font-medium underline-offset-4 hover:underline"
        >
          {name}
        </Link>
        <span className="text-right text-sm text-[var(--color-text-faint)] sm:text-left">{kind}</span>
        <span className="order-1 text-right text-sm sm:order-none sm:text-left">
          {status && <StatusPill status={status} />}
        </span>
        <span title={domain} className="truncate text-sm text-[var(--color-text-faint)] sm:text-right">
          {domainHref ? (
            <a
              href={domainHref}
              target="_blank"
              rel="noreferrer"
              className="text-[var(--color-text-muted)] underline decoration-[var(--color-text-faint)] underline-offset-4 hover:text-[var(--color-text)]"
            >
              {domain}
            </a>
          ) : (
            domain
          )}
        </span>
        {note && (
          <span className="order-2 col-span-full text-sm text-[var(--color-text-muted)]">{note}</span>
        )}
      </div>

      {(onUpdate || onDelete) && (
        <DropdownMenu
          trigger={
            <Button
              variant="ghost"
              size="icon"
              aria-label={`Actions for ${name}`}
              className="h-9 w-9 text-[var(--color-text-faint)]"
            >
              <MoreVertical className="h-4 w-4" />
            </Button>
          }
        >
          {onUpdate && (
            <DropdownMenuItem onClick={onUpdate}>
              <Pencil className="h-4 w-4" />
              Update
            </DropdownMenuItem>
          )}
          {onDelete && (
            <DropdownMenuItem destructive onClick={onDelete}>
              <Trash2 className="h-4 w-4" />
              Delete
            </DropdownMenuItem>
          )}
        </DropdownMenu>
      )}
    </li>
  );
}

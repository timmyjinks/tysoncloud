import { Link } from "@tanstack/react-router";
import { MoreVertical, Pencil, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuItem } from "@/components/ui/dropdown-menu";

type ProjectRowProps = {
  name: string;
  href: string;
  onUpdate: () => void;
  onDelete: () => void;
};

export function ProjectRow({ name, href, onUpdate, onDelete }: ProjectRowProps) {
  return (
    <li className="flex items-center gap-4">
      <Link
        to={href}
        className="min-w-0 flex-1 wrap-anywhere py-3.5 font-medium hover:text-[var(--color-accent)]"
      >
        {name}
      </Link>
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
        <DropdownMenuItem onClick={onUpdate}>
          <Pencil className="h-4 w-4" />
          Update
        </DropdownMenuItem>
        <DropdownMenuItem destructive onClick={onDelete}>
          <Trash2 className="h-4 w-4" />
          Delete
        </DropdownMenuItem>
      </DropdownMenu>
    </li>
  );
}

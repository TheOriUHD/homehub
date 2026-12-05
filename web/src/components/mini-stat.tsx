import type { LucideIcon } from "lucide-react";
import { cn } from "@/lib/utils";
import { Card } from "@/ui/card";

/**
 * MiniStat is the compact dashboard tile shared by the module landing pages:
 * icon, label, value, optional sub-text and severity tone.
 */
export function MiniStat({
  icon: Icon,
  label,
  value,
  sub,
  tone,
  className,
}: {
  icon: LucideIcon;
  label: string;
  value: string | number;
  sub?: string;
  tone?: "danger" | "success" | "warning";
  className?: string;
}) {
  return (
    <Card className={cn("p-3", className)}>
      <div className="flex items-center gap-2">
        <Icon
          className={cn(
            "size-4",
            tone === "danger" && "text-danger",
            tone === "success" && "text-success",
            tone === "warning" && "text-warning",
            !tone && "text-fg-subtle",
          )}
          aria-hidden
        />
        <p className="text-fg-muted truncate text-xs">{label}</p>
      </div>
      <p className="text-fg mt-1 truncate text-base font-semibold tabular-nums">
        {value}
        {sub && <span className="text-fg-muted ml-1.5 text-xs font-normal">{sub}</span>}
      </p>
    </Card>
  );
}

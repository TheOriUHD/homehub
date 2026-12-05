import type { HTMLAttributes, ReactNode } from "react";
import { Glass } from "glisse";
import { GLASS } from "@/lib/look";
import { cn } from "@/lib/utils";

/** Card is a pane of Glisse glass, or a flat card in the classic look. */
export function Card({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return GLASS ? <Glass className={cn("card", className)} {...props} /> : <div className={cn("card", className)} {...props} />;
}

export function CardHeader({
  title,
  description,
  actions,
  className,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("border-edge flex flex-wrap items-center justify-between gap-3 border-b px-4 py-3", className)}>
      <div className="min-w-0">
        <h2 className="text-fg text-base font-semibold">{title}</h2>
        {description && <p className="text-fg-muted text-xs">{description}</p>}
      </div>
      {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
    </div>
  );
}

export function CardBody({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("px-4 py-3", className)} {...props} />;
}

import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

/**
 * PageHeader is the one header every page uses: a title, an optional
 * single-line context, and actions on the right. `title` may carry a Badge or
 * StatusText beside the name. Put a back link in `leading`.
 */
export function PageHeader({
  title,
  context,
  actions,
  leading,
  className,
}: {
  title: ReactNode;
  context?: ReactNode;
  actions?: ReactNode;
  leading?: ReactNode;
  className?: string;
}) {
  return (
    <header className={cn("mb-4 flex flex-wrap items-center gap-x-4 gap-y-2", className)}>
      {leading}
      <div className="min-w-0 flex-[1_1_16rem]">
        <h1 className="text-fg flex min-w-0 flex-wrap items-center gap-x-2 text-xl font-semibold">{title}</h1>
        {context && <p className="text-fg-muted truncate text-sm">{context}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </header>
  );
}

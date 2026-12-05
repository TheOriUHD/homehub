import type { HTMLAttributes, TdHTMLAttributes, ThHTMLAttributes } from "react";
import { cn } from "@/lib/utils";
import { CONSOLE } from "@/lib/look";

/**
 * Table primitives at the app's density: 32px header, 36px rows, 13px text.
 * Wrap in a Card for the framed look. A row action fits at Button size="sm".
 */
export function Table({ className, ...props }: HTMLAttributes<HTMLTableElement>) {
  return (
    <div className="w-full overflow-x-auto">
      <table className={cn("w-full border-collapse text-sm tabular-nums", className)} {...props} />
    </div>
  );
}

export function THead({ className, ...props }: HTMLAttributes<HTMLTableSectionElement>) {
  return <thead className={cn("border-edge border-b", className)} {...props} />;
}

export function TBody(props: HTMLAttributes<HTMLTableSectionElement>) {
  return <tbody {...props} />;
}

export function TR({ className, interactive, ...props }: HTMLAttributes<HTMLTableRowElement> & { interactive?: boolean }) {
  return (
    <tr
      className={cn(
        "border-edge border-b last:border-b-0",
        interactive && "hover:bg-surface-hover cursor-pointer transition-colors",
        className,
      )}
      {...props}
    />
  );
}

export function TH({ className, ...props }: ThHTMLAttributes<HTMLTableCellElement>) {
  return (
    <th
      className={cn(
        // The console draws UniFi's header row: 36px, white, semibold, 14px.
        CONSOLE
          ? "text-fg h-9 px-3 text-left text-sm font-semibold whitespace-nowrap first:pl-4 last:pr-4"
          : "text-fg-muted h-8 px-3 py-1 text-left first:pl-4 last:pr-4 text-xs font-medium whitespace-nowrap",
        className,
      )}
      {...props}
    />
  );
}

export function TD({ className, ...props }: TdHTMLAttributes<HTMLTableCellElement>) {
  return (
    <td
      className={cn("h-9 px-3 py-0.5 align-middle first:pl-4 last:pr-4", CONSOLE && "text-fg/80", className)}
      {...props}
    />
  );
}

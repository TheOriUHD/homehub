import type { HTMLAttributes } from "react";
import { cn } from "@/lib/utils";

/** Skeleton is the placeholder shown while real data loads. */
export function Skeleton({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      aria-hidden
      className={cn(
        "bg-bg-subtle rounded-md animate-[hh-skeleton_1.4s_ease-in-out_infinite]",
        className,
      )}
      {...props}
    />
  );
}

/** SkeletonRows renders a stack of line placeholders for tables/lists. */
export function SkeletonRows({ rows = 4, className }: { rows?: number; className?: string }) {
  return (
    <div className={cn("space-y-1", className)}>
      {Array.from({ length: rows }, (_, i) => (
        <Skeleton key={i} className="h-8 w-full" />
      ))}
    </div>
  );
}

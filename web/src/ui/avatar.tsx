import { cn } from "@/lib/utils";

/** Avatar is the round initials mark for a person. */
export function Avatar({ initials, size = "md", className }: { initials: string; size?: "sm" | "md"; className?: string }) {
  return (
    <span
      aria-hidden
      className={cn(
        "bg-bg-subtle border-edge text-fg-muted flex shrink-0 items-center justify-center rounded-full border text-xs font-medium",
        size === "sm" ? "size-6" : "size-7",
        className,
      )}
    >
      {initials}
    </span>
  );
}

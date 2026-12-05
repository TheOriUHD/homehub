import type { HTMLAttributes, ReactNode } from "react";
import { cn } from "@/lib/utils";

export type Tone = "neutral" | "accent" | "success" | "warning" | "danger" | "info";

const tones: Record<Tone, string> = {
  neutral: "bg-bg-subtle text-fg-muted border-edge",
  accent: "bg-accent-soft text-accent-soft-fg border-transparent",
  success: "bg-success-soft text-success-soft-fg border-transparent",
  warning: "bg-warning-soft text-warning-soft-fg border-transparent",
  danger: "bg-danger-soft text-danger-soft-fg border-transparent",
  info: "bg-info-soft text-info-soft-fg border-transparent",
};

/** Badge is a small rectangle for state only. In tables prefer StatusText. */
export function Badge({
  tone = "neutral",
  className,
  ...props
}: HTMLAttributes<HTMLSpanElement> & { tone?: Tone }) {
  return (
    <span
      className={cn(
        "inline-flex h-5 items-center gap-1 rounded-sm border px-1.5 text-xs font-medium whitespace-nowrap",
        tones[tone],
        className,
      )}
      {...props}
    />
  );
}

const dotColors: Record<Tone, string> = {
  neutral: "bg-fg-subtle",
  accent: "bg-accent",
  success: "bg-success",
  warning: "bg-warning",
  danger: "bg-danger",
  info: "bg-info",
};

/**
 * StatusDot is the tiny live-state indicator used beside names. `pulse` is
 * accepted for existing callers and draws nothing: state does not animate.
 */
export function StatusDot({
  tone,
  size = "md",
  className,
}: {
  tone: Tone;
  pulse?: boolean;
  size?: "sm" | "md";
  className?: string;
}) {
  return (
    <span
      aria-hidden
      className={cn("inline-block shrink-0 rounded-full", size === "sm" ? "size-1.5" : "size-2", dotColors[tone], className)}
    />
  );
}

/** StatusText is the table form of state: a dot with plain text beside it. */
export function StatusText({ tone, className, children }: { tone: Tone; className?: string; children: ReactNode }) {
  return (
    <span className={cn("text-fg inline-flex items-center gap-1.5 whitespace-nowrap", className)}>
      <StatusDot tone={tone} />
      {children}
    </span>
  );
}

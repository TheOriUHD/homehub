import * as TooltipPrimitive from "@radix-ui/react-tooltip";
import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

export const TooltipProvider = TooltipPrimitive.Provider;

export function Tooltip({
  label,
  className,
  side = "top",
  children,
}: {
  label: ReactNode;
  /** Which side of the trigger the bubble opens on. */
  side?: "top" | "bottom" | "left" | "right";
  /** Overrides for the bubble — width caps, wrapping, or a themed surface
   *  instead of the default inverted chip. */
  className?: string;
  children: ReactNode;
}) {
  return (
    <TooltipPrimitive.Root delayDuration={350}>
      <TooltipPrimitive.Trigger asChild>{children}</TooltipPrimitive.Trigger>
      <TooltipPrimitive.Portal>
        <TooltipPrimitive.Content
          side={side}
          sideOffset={6}
          className={cn(
            "bg-fg text-bg shadow-overlay z-[70] max-w-72 rounded-md px-2 py-1 text-xs",
            "animate-[hh-fade-in_100ms_var(--ease-out-quick)]",
            className,
          )}
        >
          {label}
        </TooltipPrimitive.Content>
      </TooltipPrimitive.Portal>
    </TooltipPrimitive.Root>
  );
}

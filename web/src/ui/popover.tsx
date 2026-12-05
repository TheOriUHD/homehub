import * as PopoverPrimitive from "@radix-ui/react-popover";
import type { ComponentPropsWithoutRef } from "react";
import { cn } from "@/lib/utils";

export const Popover = PopoverPrimitive.Root;
export const PopoverTrigger = PopoverPrimitive.Trigger;

export function PopoverContent({
  className,
  sideOffset = 6,
  align = "end",
  ...props
}: ComponentPropsWithoutRef<typeof PopoverPrimitive.Content>) {
  return (
    <PopoverPrimitive.Portal>
      <PopoverPrimitive.Content
        sideOffset={sideOffset}
        align={align}
        className={cn(
          "bg-overlay border-edge shadow-overlay z-[70] w-60 rounded-xl border p-3",
          "animate-[hh-pop-in_120ms_var(--ease-out-quick)]",
          className,
        )}
        {...props}
      />
    </PopoverPrimitive.Portal>
  );
}

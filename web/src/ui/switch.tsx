import * as SwitchPrimitive from "@radix-ui/react-switch";
import { forwardRef, type ButtonHTMLAttributes } from "react";
import { Switch as GlassSwitch } from "glisse";
import { GLASS } from "@/lib/look";
import { cn } from "@/lib/utils";

type SwitchProps = Omit<ButtonHTMLAttributes<HTMLButtonElement>, "value" | "defaultValue" | "defaultChecked" | "onChange"> & {
  checked?: boolean;
  defaultChecked?: boolean;
  onCheckedChange?: (checked: boolean) => void;
};

/** Glisse's switch, which keeps the props HomeHub's Radix one took. */
const LiquidSwitch = forwardRef<HTMLButtonElement, SwitchProps>((props, ref) => <GlassSwitch ref={ref} {...props} />);
LiquidSwitch.displayName = "Switch";

const ClassicSwitch = forwardRef<HTMLButtonElement, SwitchProps>(({ className, ...props }, ref) => (
  <SwitchPrimitive.Root
    ref={ref}
    className={cn(
      // aria-checked, not data-state: wrapping a Switch in a Tooltip lets
      // Tooltip.Trigger stamp its own data-state ("closed") over the
      // Switch's, which left checked tracks grey. aria-checked is the
      // Switch's alone.
      "bg-fg-subtle aria-checked:bg-accent relative h-4.5 w-8 shrink-0 cursor-pointer rounded-full transition-colors",
      "disabled:cursor-not-allowed disabled:opacity-50",
      className,
    )}
    {...props}
  >
    <SwitchPrimitive.Thumb className="bg-switch-thumb block size-3.5 translate-x-0.5 rounded-full transition-transform data-[state=checked]:translate-x-4" />
  </SwitchPrimitive.Root>
));
ClassicSwitch.displayName = "Switch";

export const Switch = GLASS ? LiquidSwitch : ClassicSwitch;

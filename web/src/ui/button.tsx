import { forwardRef, type ButtonHTMLAttributes } from "react";
import { Button as GlassButton } from "glisse";
import { Loader2 } from "lucide-react";
import { CONSOLE, GLASS } from "@/lib/look";
import { cn } from "@/lib/utils";

type Variant = "primary" | "secondary" | "ghost" | "danger" | "danger-ghost";
type Size = "sm" | "md" | "lg" | "icon";

export type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: Variant;
  size?: Size;
  loading?: boolean;
};

const sizes: Record<Size, string> = {
  sm: "hh-button-sm",
  md: "hh-button-md",
  lg: "hh-button-lg",
  icon: "hh-button-icon",
};

// Ghost buttons stay plain text, as toolbar buttons do on iOS. They are also the
// many small ones in tables and toolbars: a glass button refracts its own
// backdrop, and dozens at once would cost every frame.
const plain: Record<"ghost" | "danger-ghost", string> = {
  ghost: "text-fg-muted hover:text-fg hover:bg-surface-hover",
  "danger-ghost": "text-danger hover:bg-danger-soft",
};

const classicVariants: Record<Variant, string> = {
  primary: "bg-accent text-accent-fg hover:bg-accent-hover border border-transparent",
  secondary: "bg-surface text-fg border border-edge hover:bg-surface-hover hover:border-edge-strong",
  ghost: "text-fg-muted hover:text-fg hover:bg-surface-hover border border-transparent",
  danger: "bg-danger text-accent-fg hover:bg-danger-hover border border-transparent",
  "danger-ghost": "text-danger hover:bg-danger-soft border border-transparent",
};

// The console draws UniFi's buttons: 32px, 6px corners, #006fff fill.
const consoleVariants: Record<Variant, string> = {
  primary: "u-btn-primary",
  secondary: "u-btn-ghost",
  ghost: "u-btn border-transparent text-fg-muted hover:text-fg hover:bg-white/[0.04]",
  danger: "u-btn-danger",
  "danger-ghost": "u-btn border-transparent text-danger hover:bg-danger/10",
};

const classicSizes: Record<Size, string> = {
  sm: "h-7.5 px-2.5 gap-1.5",
  md: "h-8 px-3 gap-1.5",
  lg: "h-8 px-4 gap-2",
  icon: "size-8",
};

/**
 * Button keeps HomeHub's variants and sizes on top of Glisse's: primary and
 * danger are its filled button, secondary its clear glass one.
 */
export const Button = forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant = "secondary", size = "md", loading, disabled, children, ...props }, ref) => {
    const content = (
      <>
        {loading && <Loader2 aria-hidden className="size-4 animate-spin" />}
        {children}
      </>
    );
    if (CONSOLE) {
      return (
        <button
          ref={ref}
          disabled={disabled || loading}
          className={cn(
            consoleVariants[variant],
            "[&_svg]:size-4",
            size === "icon" && "w-8 px-0",
            size === "sm" && "h-7 px-2.5 text-[13px]",
            className,
          )}
          {...props}
        >
          {content}
        </button>
      );
    }
    if (!GLASS) {
      return (
        <button
          ref={ref}
          disabled={disabled || loading}
          className={cn(
            "inline-flex shrink-0 cursor-pointer items-center justify-center rounded-md text-sm font-medium transition-colors select-none",
            "disabled:pointer-events-none disabled:opacity-50 [&_svg]:size-4",
            classicVariants[variant],
            classicSizes[size],
            className,
          )}
          {...props}
        >
          {content}
        </button>
      );
    }
    if (variant === "ghost" || variant === "danger-ghost") {
      return (
        <button
          ref={ref}
          type="button"
          disabled={disabled || loading}
          className={cn(
            // Glisse's filled buttons space their icon; these plain ones need it said.
            "hh-button inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 font-medium transition-colors select-none",
            "disabled:pointer-events-none disabled:opacity-50 [&_svg]:size-4",
            plain[variant],
            sizes[size],
            className,
          )}
          {...props}
        >
          {content}
        </button>
      );
    }
    return (
      <GlassButton
        ref={ref}
        variant={variant === "secondary" ? "glass" : "filled"}
        destructive={variant === "danger"}
        disabled={disabled || loading}
        // Glisse makes a lone icon a circle; HomeHub says so with the size.
        {...(size === "icon" ? { "data-icon": "only" } : {})}
        className={cn("hh-button font-medium disabled:pointer-events-none disabled:opacity-50 [&_svg]:size-4", sizes[size], className)}
        {...props}
      >
        {content}
      </GlassButton>
    );
  },
);
Button.displayName = "Button";

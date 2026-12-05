import type { HTMLAttributes } from "react";
import { Glass } from "glisse";
import { GLASS } from "@/lib/look";
import { cn } from "@/lib/utils";

/** A pane of the landing page: Glisse glass, or the page's own frosted box in the classic look. */
export function Pane({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return GLASS ? <Glass className={className} {...props} /> : <div className={cn("glass", className)} {...props} />;
}

/** Text and track colours: white over the glass, the theme's own in the classic look. */
export const ink = GLASS
  ? { strong: "text-white", soft: "text-white/75", faint: "text-white/70", track: "bg-white/15", fill: "bg-white/70" }
  : { strong: "text-fg", soft: "text-fg-muted", faint: "text-fg-muted", track: "bg-edge", fill: "bg-fg-muted" };

/** The page's own scene: glass over a picture, or the app's flat page. */
export const SCENE = GLASS ? "glass-scene theme-dark" : "flat-scene";

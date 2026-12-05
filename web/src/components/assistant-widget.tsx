import { CONSOLE } from "@/lib/look";
import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useRouterState } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Expand, Sparkles, X } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { cn } from "@/lib/utils";
import { AssistantChatPane } from "./assistant-chat";


// The console look has a bottom bar below the desktop break; float above it.
const ABOVE_BAR = CONSOLE && "max-lg:bottom-[calc(64px+env(safe-area-inset-bottom))]";

/**
 * The always-there assistant: a sparkle button floating bottom-right on
 * every page, expanding into a compact support-style chat. Same
 * conversation as the /assistant page (shared query keys), so moving
 * between the two is seamless. Hidden while the assistant is disabled and
 * on the assistant page itself (no point doubling up).
 *
 * Layering: the launcher and panel sit at z-[55] — ABOVE modal dialogs
 * (z-50), below toasts (z-[60]) — so the assistant stays reachable while an
 * expanded camera, console, or any other dialog is open. Radix dialogs are
 * modal and would otherwise treat a click here as "outside" and close
 * themselves, so both surfaces carry data-assistant-widget, which
 * DialogContent checks before honouring an outside interaction.
 *
 * Anything that pops out of the panel — the model menu, entity popovers,
 * tooltips — is portaled to <body> and therefore competes with the panel on
 * z-index alone, so those layers sit at z-[70] (ui/dropdown, popover, select,
 * tooltip). At z-50 the menu opened *behind* this panel: still clickable,
 * because Radix turns pointer events off everywhere else, but invisible.
 */
export function AssistantWidget() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const pathname = useRouterState({ select: (s) => s.location.pathname });

  const state = useQuery({
    queryKey: ["assistant"],
    queryFn: async () => unwrap(await api.GET("/assistant")),
  });

  // Escape closes the panel from anywhere — unless a menu or dialog inside
  // it already took the key. Radix dismisses its layer in a capture-phase
  // listener and marks the event, so honouring it here would close the menu
  // and the whole panel in one press.
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !e.defaultPrevented) setOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open]);

  if (!state.data?.enabled || pathname.startsWith("/assistant")) return null;

  return (
    <>
      {open && (
        <div
          className={cn(
            "border-edge bg-surface fixed right-4 bottom-4 z-[55] flex flex-col overflow-hidden rounded-xl border shadow-overlay",
            ABOVE_BAR,
            "h-[min(600px,calc(100dvh-5rem))] w-[min(400px,calc(100vw-2rem))]",
            "animate-[hh-pop-in_120ms_var(--ease-out-quick)]",
          )}
          role="dialog"
          aria-label={t("assistant.title")}
          data-assistant-widget=""
        >
          <div className="border-edge flex h-11 items-center gap-1 border-b pr-2 pl-3">
            <p className="text-fg min-w-0 flex-1 truncate text-base font-semibold">{t("assistant.title")}</p>
            <Link
              to="/assistant"
              onClick={() => setOpen(false)}
              aria-label={t("assistant.openFull")}
              className="interactive-muted flex size-7 items-center justify-center"
            >
              <Expand className="size-4" />
            </Link>
            <button
              type="button"
              onClick={() => setOpen(false)}
              aria-label={t("common.close")}
              className="interactive-muted flex size-7 cursor-pointer items-center justify-center"
            >
              <X className="size-4" />
            </button>
          </div>
          <div className="flex min-h-0 flex-1 flex-col p-3">
            <AssistantChatPane variant="widget" />
          </div>
        </div>
      )}

      {!open && (
        <button
          type="button"
          onClick={() => setOpen(true)}
          aria-label={t("assistant.openWidget")}
          data-assistant-widget=""
          className={cn(
            "bg-overlay border-edge text-fg-muted hover:text-fg hover:bg-surface-hover shadow-overlay fixed right-4 bottom-4 z-[55] flex size-8 cursor-pointer items-center justify-center rounded-lg border transition-colors",
            ABOVE_BAR,
            "animate-[hh-pop-in_120ms_var(--ease-out-quick)]",
          )}
        >
          <Sparkles className="size-4" />
        </button>
      )}
    </>
  );
}

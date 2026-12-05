import { useState, type ReactNode } from "react";
import { Check, Copy } from "lucide-react";
import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";
import { Card } from "@/ui/card";

/**
 * Small shared primitives so every utility looks like the same app. Tools
 * compose these with the design system (Input, Field, Button, Select,
 * Switch, useToast) — no tool should hand-roll card chrome or copy buttons.
 */

/** Frame and item classes for a segmented control (mode tabs in a tool). */
export const SEGMENTS = "bg-bg-subtle border-edge inline-flex items-center gap-0.5 rounded-md border p-0.5";
export function segment(on: boolean) {
  return cn(
    "inline-flex h-6.5 cursor-pointer items-center gap-1.5 rounded-sm px-2.5 text-sm font-medium transition-colors",
    on ? "bg-surface text-fg" : "text-fg-muted hover:text-fg",
  );
}

/** A titled panel. Use one or two per tool to group inputs / outputs. */
export function ToolCard({
  title,
  right,
  children,
  className,
}: {
  title?: ReactNode;
  right?: ReactNode;
  children: ReactNode;
  className?: string;
}) {
  return (
    <Card className={cn("p-4", className)}>
      {(title || right) && (
        <div className="mb-3 flex items-center gap-2">
          {title && <h2 className="text-fg text-base font-semibold">{title}</h2>}
          <span className="flex-1" />
          {right}
        </div>
      )}
      {children}
    </Card>
  );
}

/** Copy-to-clipboard button with a transient check. Works on insecure LAN
 *  origins too (falls back to a textarea + execCommand). */
export function CopyIconButton({ value, label, className }: { value: string; label?: string; className?: string }) {
  const { t } = useTranslation();
  const name = label ?? t("common.copy");
  const [done, setDone] = useState(false);
  const copy = async () => {
    try {
      if (navigator.clipboard?.writeText) await navigator.clipboard.writeText(value);
      else {
        const ta = document.createElement("textarea");
        ta.value = value;
        ta.style.position = "fixed";
        ta.style.opacity = "0";
        document.body.appendChild(ta);
        ta.select();
        document.execCommand("copy");
        document.body.removeChild(ta);
      }
      setDone(true);
      setTimeout(() => setDone(false), 1200);
    } catch {
      /* ignore */
    }
  };
  return (
    <button
      type="button"
      onClick={copy}
      aria-label={name}
      title={name}
      className={cn(
        "text-fg-subtle hover:text-fg hover:bg-bg-subtle inline-flex size-7 shrink-0 items-center justify-center rounded-md transition-colors",
        className,
      )}
    >
      {done ? <Check className="size-4 text-success" /> : <Copy className="size-4" />}
    </button>
  );
}

/** A read-only labeled result value with a copy affordance. */
export function ResultRow({ label, value, mono = true }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="flex items-center gap-2 py-1">
      <span className="text-fg-muted w-40 shrink-0 text-xs">{label}</span>
      <span className={cn("text-fg min-w-0 flex-1 truncate text-sm", mono && "font-mono")}>{value || "—"}</span>
      {value && <CopyIconButton value={value} />}
    </div>
  );
}

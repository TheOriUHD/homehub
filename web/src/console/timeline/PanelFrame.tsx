import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { X, type LucideIcon } from "lucide-react";
import { cn } from "@/lib/utils";

/** One panel beside the scrubber: a filled frame with a 40px title row. */
export function PanelFrame({
  icon: Icon,
  grip,
  title,
  sub,
  right,
  onRemove,
  className,
  children,
}: {
  icon: LucideIcon;
  /** The move handle from the grid. */
  grip?: ReactNode;
  title: ReactNode;
  sub?: ReactNode;
  right?: ReactNode;
  onRemove: () => void;
  className?: string;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  return (
    <section className={cn("u-frame flex min-w-0 flex-col overflow-hidden", className)}>
      <header className="flex h-10 shrink-0 items-center gap-2 pr-1.5 pl-3">
        {grip}
        <Icon className="text-fg-muted size-4 shrink-0" aria-hidden />
        <span className="text-fg min-w-0 shrink truncate text-[13px] font-semibold">{title}</span>
        {sub && <span className="text-fg-faint min-w-0 flex-1 truncate text-xs">{sub}</span>}
        <span className="ml-auto flex shrink-0 items-center gap-2">
          {right}
          <button type="button" className="u-btn-icon size-7" onClick={onRemove} aria-label={t("console.timeline.removePanel")} title={t("console.timeline.removePanel")}>
            <X className="size-3.5" />
          </button>
        </span>
      </header>
      {children}
    </section>
  );
}

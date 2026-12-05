import type { ReactNode } from "react";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { ArrowLeft, ArrowLeftRight, CloudDownload, FileCode2, FolderOpen, LayoutGrid } from "lucide-react";
import { cn } from "@/lib/utils";
import { CATEGORY_ORDER, TOOLS } from "./registry";

/**
 * The Utilities workbench: a persistent left sidebar (the big three apps
 * pinned on top, then the categorized tools) beside the open utility. Every
 * page under /tools/* renders inside this frame; the list at /tools is the
 * landing that folds into it. The frame is fixed to the viewport height: the
 * sidebar scrolls on its own and only the right pane scrolls with content.
 */

const BIG_APPS = [
  { to: "/tools/editor", seg: "editor", icon: FileCode2, key: "editor" },
  { to: "/tools/files", seg: "files", icon: FolderOpen, key: "files" },
  { to: "/tools/convert", seg: "convert", icon: ArrowLeftRight, key: "converter" },
  { to: "/tools/download", seg: "download", icon: CloudDownload, key: "downloader" },
] as const;

/** The active tool/app id from the path, e.g. /tools/subnet → "subnet". */
function activeSegment(pathname: string): string {
  if (!pathname.startsWith("/tools/")) return "";
  return pathname.slice("/tools/".length).split("/")[0];
}

export function WorkbenchLayout({ children }: { children: ReactNode }) {
  const { t } = useTranslation();
  return (
    <div className="flex h-[calc(100dvh-5rem)] flex-col gap-2 overflow-hidden md:flex-row md:gap-4">
      <WorkbenchSidebar />
      {/* Phones have no room for the sidebar; the list is one link away. */}
      <Link to="/tools" className="text-fg-muted hover:text-fg flex shrink-0 items-center gap-1.5 text-sm md:hidden">
        <ArrowLeft className="size-4" />
        {t("tools.workbench.allUtilities")}
      </Link>
      {/* The pane is a fixed-height flex column with no scroll of its own —
          each page owns its scrolling, so the page itself never scrolls. */}
      <div className="flex min-w-0 min-h-0 flex-1 flex-col">{children}</div>
    </div>
  );
}

function WorkbenchSidebar() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const active = activeSegment(pathname);

  return (
    <aside className="border-edge bg-surface hidden h-full w-56 shrink-0 flex-col overflow-y-auto rounded-lg border md:flex">
      {/* back to the tile grid */}
      <button
        type="button"
        onClick={() => void navigate({ to: "/tools" })}
        className="text-fg-muted hover:text-fg hover:bg-bg-subtle border-edge flex h-9 shrink-0 cursor-pointer items-center gap-2 border-b px-3 text-sm font-medium"
      >
        <LayoutGrid className="size-4" />
        {t("tools.workbench.allUtilities")}
      </button>

      {/* the big three, pinned on top */}
      <div className="border-edge shrink-0 space-y-0.5 border-b p-1">
        {BIG_APPS.map((app) => {
          const on = active === app.seg;
          return (
            <Link
              key={app.key}
              to={app.to}
              className={cn(
                "flex h-8 items-center gap-2 rounded-md px-2 text-sm transition-colors",
                on
                  ? "bg-accent-soft text-accent-soft-fg font-medium"
                  : "text-fg-muted hover:text-fg hover:bg-bg-subtle",
              )}
            >
              <app.icon className="size-4" />
              {t(`tools.${app.key}.title`)}
            </Link>
          );
        })}
      </div>

      {/* categories */}
      <div className="p-1">
        {CATEGORY_ORDER.map((cat) => {
          const tools = TOOLS.filter((x) => x.category === cat);
          if (tools.length === 0) return null;
          return (
            <div key={cat} className="mb-2">
              <p className="text-fg-subtle px-2 pt-2 pb-1 text-xs font-medium">{t(`tools.categories.${cat}`)}</p>
              <div className="space-y-0.5">
                {tools.map((tool) => (
                  <Link
                    key={tool.id}
                    to="/tools/$toolId"
                    params={{ toolId: tool.id }}
                    className={cn(
                      "flex h-8 items-center gap-2 rounded-md px-2 text-sm transition-colors",
                      active === tool.id
                        ? "bg-accent-soft text-accent-soft-fg font-medium"
                        : "text-fg-muted hover:text-fg hover:bg-bg-subtle",
                    )}
                  >
                    <tool.icon className="size-4 shrink-0" />
                    <span className="truncate">{t(`tools.utility.${tool.id}.title`)}</span>
                  </Link>
                ))}
              </div>
            </div>
          );
        })}
      </div>
    </aside>
  );
}

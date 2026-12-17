import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { ArrowLeft, BellRing, Brain, CalendarSync, Repeat, Sparkles } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { cn } from "@/lib/utils";
import { PageHeader } from "@/ui/page-header";
import { MemoryTab } from "./memory";
import { PatternsTab } from "./patterns";
import { RemindersTab } from "./reminders";
import { RoutinesTab } from "./routines";
import { ProactiveTab } from "./proactive";

export const HUB_TABS = ["memory", "patterns", "reminders", "routines", "proactive"] as const;
export type HubTab = (typeof HUB_TABS)[number];

const icons: Record<HubTab, LucideIcon> = {
  memory: Brain,
  patterns: CalendarSync,
  reminders: BellRing,
  routines: Repeat,
  proactive: Sparkles,
};

/**
 * The assistant's long-term side, per person: what it remembers, how their
 * recurring appointments usually look, reminders, routines it runs on a
 * schedule, and what it may start on its own. Everything here belongs to the
 * signed-in user only; nobody else, admins included, sees it.
 */
export function AssistantHubPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as { tab?: string };
  const tab: HubTab = HUB_TABS.includes(search.tab as HubTab) ? (search.tab as HubTab) : "memory";

  // Counts on the tabs, from the lists each tab loads anyway.
  const memories = useQuery({
    queryKey: ["assistant", "memories"],
    queryFn: async () => unwrap(await api.GET("/assistant/memories")),
  });
  const patterns = useQuery({
    queryKey: ["assistant", "patterns"],
    queryFn: async () => unwrap(await api.GET("/assistant/patterns")),
  });
  const reminders = useQuery({
    queryKey: ["assistant", "reminders"],
    queryFn: async () => unwrap(await api.GET("/assistant/reminders")),
  });
  const routines = useQuery({
    queryKey: ["assistant", "routines"],
    queryFn: async () => unwrap(await api.GET("/assistant/routines")),
  });
  const counts: Partial<Record<HubTab, number>> = {
    memory: memories.data?.length,
    patterns: patterns.data?.length,
    reminders: reminders.data?.filter((r) => r.status === "pending").length,
    routines: routines.data?.length,
  };
  const attention: Partial<Record<HubTab, boolean>> = {
    patterns: (patterns.data ?? []).some((p) => !p.confirmed),
  };

  return (
    <div className="space-y-4">
      <PageHeader
        leading={
          <Link
            to="/assistant"
            aria-label={t("assistantHub.back")}
            className="interactive-muted flex size-8 items-center justify-center"
          >
            <ArrowLeft className="size-4" />
          </Link>
        }
        title={t("assistantHub.title")}
        context={t("assistantHub.subtitle")}
        className="mb-0"
      />

      <div
        role="tablist"
        aria-label={t("assistantHub.title")}
        className="border-edge no-scrollbar -mx-1 flex gap-1 overflow-x-auto border-b px-1"
      >
        {HUB_TABS.map((id) => {
          const Icon = icons[id];
          const active = id === tab;
          return (
            <button
              key={id}
              type="button"
              role="tab"
              aria-selected={active}
              onClick={() => void navigate({ to: "/assistant/memory", search: { tab: id }, replace: true })}
              className={cn(
                "-mb-px flex h-10 shrink-0 cursor-pointer items-center gap-2 border-b-2 px-3 text-sm whitespace-nowrap transition-colors",
                active
                  ? "border-accent text-fg font-medium"
                  : "text-fg-muted hover:text-fg border-transparent",
              )}
            >
              <Icon className="size-4" />
              {t(`assistantHub.tabs.${id}`)}
              {counts[id] !== undefined && counts[id]! > 0 && (
                <span className="text-fg-subtle text-xs tabular-nums">{counts[id]}</span>
              )}
              {attention[id] && <span aria-hidden className="bg-warning size-1.5 rounded-sm" />}
            </button>
          );
        })}
      </div>

      <div role="tabpanel">
        {tab === "memory" && <MemoryTab />}
        {tab === "patterns" && <PatternsTab />}
        {tab === "reminders" && <RemindersTab />}
        {tab === "routines" && <RoutinesTab />}
        {tab === "proactive" && <ProactiveTab />}
      </div>
    </div>
  );
}

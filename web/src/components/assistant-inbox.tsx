import { useState } from "react";
import { useTranslation } from "react-i18next";
import { BellRing, CalendarClock, CalendarSync, Inbox, Repeat, Sparkles, Sunrise } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import {
  useAssistantConversation,
  useMarkProactiveRead,
  useOpenProactive,
  useProactiveFeed,
  type ProactiveEntry,
} from "@/lib/assistant-inbox";
import { cn, formatRelative } from "@/lib/utils";
import { Button } from "@/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/ui/popover";
import { SkeletonRows } from "@/ui/skeleton";
import { ErrorState } from "@/ui/states";
import { Tooltip } from "@/ui/tooltip";

export const proactiveKindIcon: Record<ProactiveEntry["kind"], LucideIcon> = {
  reminder: BellRing,
  follow_up: CalendarSync,
  heads_up: CalendarClock,
  brief: Sunrise,
  routine: Repeat,
  initiative: Sparkles,
};

/** The count on an entry point: a small accent tag, capped at 9+. */
export function UnreadCount({ count, className }: { count: number; className?: string }) {
  if (count <= 0) return null;
  return (
    <span
      className={cn(
        "bg-accent text-accent-fg flex h-4 min-w-4 items-center justify-center rounded-sm px-0.5 text-[11px] leading-none font-medium tabular-nums",
        className,
      )}
    >
      {count > 9 ? "9+" : count}
    </span>
  );
}

/**
 * The inbox of messages the assistant started on its own (reminders,
 * follow-ups, heads-ups, briefs, routine results). Each opens the
 * conversation it started, right in this chat, and is marked read.
 */
export function AssistantInboxButton({ compact }: { compact?: boolean }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const feed = useProactiveFeed();
  const openEntry = useOpenProactive();
  const markRead = useMarkProactiveRead();
  const current = useAssistantConversation();
  const entries = feed.data ?? [];
  const unread = entries.filter((e) => !e.readAt);

  const trigger = compact ? (
    <button
      type="button"
      aria-label={t("assistantHub.inbox.title")}
      className="interactive-muted relative flex size-7 cursor-pointer items-center justify-center"
    >
      <Inbox className="size-4" />
      <UnreadCount count={unread.length} className="absolute -top-1 -right-1" />
    </button>
  ) : (
    <Button size="sm" variant="ghost" aria-label={t("assistantHub.inbox.title")}>
      <Inbox className="size-4" />
      <span className="max-sm:hidden">{t("assistantHub.inbox.title")}</span>
      <UnreadCount count={unread.length} />
    </Button>
  );

  return (
    <Popover open={open} onOpenChange={setOpen}>
      {compact ? (
        <Tooltip label={t("assistantHub.inbox.title")}>
          <PopoverTrigger asChild>{trigger}</PopoverTrigger>
        </Tooltip>
      ) : (
        <PopoverTrigger asChild>{trigger}</PopoverTrigger>
      )}
      <PopoverContent
        // Above the widget panel (z-[55]); the popover layer is already z-[70].
        data-assistant-widget=""
        className="w-[min(24rem,calc(100vw-2rem))] p-0"
      >
        <div className="border-edge flex h-11 items-center justify-between gap-2 border-b px-3">
          <h3 className="text-fg text-base font-semibold">{t("assistantHub.inbox.title")}</h3>
          {unread.length > 0 && (
            <Button size="sm" variant="ghost" onClick={() => markRead(unread.map((e) => e.id))}>
              {t("assistantHub.inbox.markAllRead")}
            </Button>
          )}
        </div>
        <div className="max-h-[min(26rem,60vh)] overflow-y-auto">
          {feed.isLoading ? (
            <SkeletonRows rows={3} className="p-3" />
          ) : feed.isError ? (
            <ErrorState error={feed.error} onRetry={() => void feed.refetch()} />
          ) : entries.length === 0 ? (
            <div className="px-4 py-8 text-center">
              <p className="text-fg-muted text-sm">{t("assistantHub.inbox.empty")}</p>
              <p className="text-fg-subtle mt-1 text-xs">{t("assistantHub.inbox.emptyBody")}</p>
            </div>
          ) : (
            <ul>
              {entries.map((e) => {
                const Icon = proactiveKindIcon[e.kind] ?? BellRing;
                const here = e.conversation === current;
                return (
                  <li key={e.id} className="border-edge border-b last:border-b-0">
                    <button
                      type="button"
                      onClick={() => {
                        openEntry(e.conversation);
                        setOpen(false);
                      }}
                      className={cn(
                        "hover:bg-surface-hover flex w-full cursor-pointer gap-2.5 px-3 py-2.5 text-left transition-colors",
                        here && "bg-surface-hover",
                      )}
                    >
                      <Icon className={cn("mt-0.5 size-4 shrink-0", e.readAt ? "text-fg-subtle" : "text-accent")} />
                      <span className="min-w-0 flex-1">
                        <span className="flex items-baseline gap-2">
                          <span
                            className={cn(
                              "min-w-0 flex-1 truncate text-sm",
                              e.readAt ? "text-fg-muted" : "text-fg font-medium",
                            )}
                          >
                            {e.title || t(`assistantHub.inbox.kinds.${e.kind}`)}
                          </span>
                          <span className="text-fg-subtle shrink-0 text-xs">{formatRelative(e.sentAt)}</span>
                        </span>
                        <span className="text-fg-muted line-clamp-2 text-xs break-words">{plain(e.text)}</span>
                      </span>
                      {!e.readAt && <span aria-hidden className="bg-accent mt-1.5 size-1.5 shrink-0 rounded-sm" />}
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}

/** Message text as one plain line for a preview: markdown marks dropped. */
export function plain(md: string): string {
  return md
    .replace(/```[\s\S]*?```/g, " ")
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/[*_`>#~|]/g, "")
    .replace(/\s+/g, " ")
    .trim();
}

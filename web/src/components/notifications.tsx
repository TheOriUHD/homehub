import { useEffect } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import * as PopoverPrimitive from "@radix-ui/react-popover";
import { Bell } from "lucide-react";
import { useTranslation } from "react-i18next";
import { api, unwrap, type AppNotification } from "@/lib/api";
import { live } from "@/lib/ws";
import { cn, formatRelative } from "@/lib/utils";
import { StatusDot } from "@/ui/badge";
import { useToast } from "@/ui/toast";
import { EmptyState } from "@/ui/states";
import { SkeletonRows } from "@/ui/skeleton";
import { Button } from "@/ui/button";

const severityTone: Record<AppNotification["severity"], "info" | "success" | "warning" | "danger"> = {
  info: "info",
  success: "success",
  warning: "warning",
  error: "danger",
};

export function NotificationsBell() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const toast = useToast();

  const query = useQuery({
    queryKey: ["notifications"],
    queryFn: async () => unwrap(await api.GET("/notifications", { params: { query: { limit: 20 } } })),
  });

  // Live inbox: new events refresh the list and surface a toast.
  useEffect(() => {
    return live.subscribe("notifications", (data) => {
      void queryClient.invalidateQueries({ queryKey: ["notifications"] });
      const n = data as AppNotification | undefined;
      if (n?.title) {
        toast(n.severity === "error" ? "error" : n.severity === "warning" ? "warning" : "info", n.title, n.body);
      }
    });
  }, [queryClient, toast]);

  const markAll = useMutation({
    mutationFn: async () => unwrap(await api.POST("/notifications/read", { body: { all: true } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["notifications"] }),
  });

  const unread = query.data?.unreadCount ?? 0;

  return (
    <PopoverPrimitive.Root>
      <PopoverPrimitive.Trigger asChild>
        <button
          className="interactive-muted relative flex size-8 cursor-pointer items-center justify-center"
          aria-label={t("nav.notifications")}
        >
          <Bell className="size-4" />
          {unread > 0 && (
            <span className="bg-accent text-accent-fg absolute -top-0.5 -right-0.5 flex h-4 min-w-4 items-center justify-center rounded-sm px-0.5 text-xs leading-none font-medium">
              {unread > 99 ? "99+" : unread}
            </span>
          )}
        </button>
      </PopoverPrimitive.Trigger>
      <PopoverPrimitive.Portal>
        <PopoverPrimitive.Content
          align="end"
          sideOffset={8}
          className="bg-overlay border-edge z-[70] w-[calc(100vw-2rem)] max-w-sm rounded-xl border shadow-overlay animate-[hh-pop-in_120ms_var(--ease-out-quick)]"
        >
          <div className="border-edge flex h-11 items-center justify-between border-b px-3">
            <h3 className="text-fg text-base font-semibold">{t("notifications.title")}</h3>
            {unread > 0 && (
              <Button size="sm" variant="ghost" loading={markAll.isPending} onClick={() => markAll.mutate()}>
                {t("notifications.markAllRead")}
              </Button>
            )}
          </div>
          <div className="max-h-96 overflow-y-auto">
            {query.isLoading ? (
              <SkeletonRows rows={3} className="p-4" />
            ) : !query.data || query.data.notifications.length === 0 ? (
              <EmptyState title={t("notifications.empty.title")} />
            ) : (
              <ul>
                {query.data.notifications.map((n) => (
                  <li key={n.id} className="border-edge flex gap-2 border-b px-3 py-2 last:border-b-0">
                    <StatusDot tone={severityTone[n.severity]} className={cn("mt-1.5", n.read && "opacity-30")} />
                    <div className="min-w-0 flex-1">
                      <p className={cn("text-sm", n.read ? "text-fg-muted" : "text-fg font-medium")}>{n.title}</p>
                      {n.body && <p className="text-fg-muted text-xs">{n.body}</p>}
                      <p className="text-fg-subtle text-xs">{formatRelative(n.ts)}</p>
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </PopoverPrimitive.Content>
      </PopoverPrimitive.Portal>
    </PopoverPrimitive.Root>
  );
}

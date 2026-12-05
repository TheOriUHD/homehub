import { useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { ChartNoAxesColumn } from "lucide-react";
import { api, isApiError, unwrap } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Segmented } from "../ui";
import { DASH, useStamp } from "./parts";

type Span = "1d" | "1w" | "1m" | "3m";
const SPAN_MS: Record<Span, number> = { "1d": 86_400_000, "1w": 7 * 86_400_000, "1m": 30 * 86_400_000, "3m": 90 * 86_400_000 };

/**
 * A side panel's Activity tab (screenshot 50): "All Activities (n)" with a
 * 1D | 1W | 1M | 3M segment, then the audit entries for one person (actorId)
 * or one thing (resource subtree), or "No activity".
 */
export function ActivityTab({ actorId, resource }: { actorId?: string; resource?: string }) {
  const { t } = useTranslation();
  const stamp = useStamp();
  const [span, setSpan] = useState<Span>("1w");
  const [since, setSince] = useState(() => Date.now() - SPAN_MS["1w"]);
  const q = useQuery({
    queryKey: ["audit", "panel", actorId ?? null, resource ?? null, since],
    queryFn: async () =>
      unwrap(
        await api.GET("/audit", {
          params: { query: { actorId, resource, from: new Date(since).toISOString(), limit: 200 } },
        }),
      ),
  });
  const entries = q.data?.entries ?? [];
  const more = q.data?.nextBefore != null;

  return (
    <PanelBlock>
      <div className="flex items-center gap-3 px-4 pt-3 pb-2">
        <h3 className="text-fg min-w-0 flex-1 text-sm font-semibold">
          {t("console.admin.activity.all")} ({entries.length}
          {more ? "+" : ""})
        </h3>
        <Segmented
          className="h-7 text-[13px] [&_.u-seg-item]:px-2.5"
          value={span}
          onChange={(s) => {
            setSpan(s);
            setSince(Date.now() - SPAN_MS[s]);
          }}
          options={(Object.keys(SPAN_MS) as Span[]).map((s) => ({ value: s, label: s.toUpperCase() }))}
        />
      </div>
      {q.isLoading ? (
        <p className="text-fg-faint px-4 py-10 text-center text-sm">{t("common.loading")}</p>
      ) : q.isError ? (
        <p className="text-danger px-4 py-6 text-sm">{isApiError(q.error) ? q.error.message : t("console.admin.loadFailed")}</p>
      ) : entries.length === 0 ? (
        <div className="flex flex-col items-center gap-3 px-4 pt-14 pb-20">
          <ChartNoAxesColumn className="text-brand size-8" strokeWidth={1.6} />
          <p className="text-fg text-sm font-semibold">{t("console.admin.activity.none")}</p>
        </div>
      ) : (
        <ul className="pb-2">
          {entries.map((e) => (
            <li key={e.id} className="border-line flex items-baseline gap-3 border-t px-4 py-2 text-sm">
              <span
                className={cn(
                  "mt-1.5 size-1.5 shrink-0 self-start rounded-full",
                  e.outcome === "success" ? "bg-online" : e.outcome === "denied" ? "bg-warn" : "bg-danger",
                )}
              />
              <span className="min-w-0 flex-1">
                <span className="text-fg block truncate">{e.action}</span>
                <span className="text-fg-muted block truncate text-[13px]">
                  {actorId ? e.resource || DASH : e.actorName || e.actorKind}
                </span>
              </span>
              <span className="text-fg-muted shrink-0 text-[13px] tabular-nums">{stamp(e.ts)}</span>
            </li>
          ))}
        </ul>
      )}
    </PanelBlock>
  );
}

/** A filled block in a side panel without a title row (UniFi's ink-800, 8px radius). */
export function PanelBlock({ children, className }: { children: ReactNode; className?: string }) {
  return <section className={cn("bg-ink-800 rounded-lg", className)}>{children}</section>;
}

/** The destructive action at a panel's foot: red text in its own filled block ("Deactivate Account"). */
export function PanelDanger({ children }: { children: ReactNode }) {
  return <PanelBlock className="flex flex-col items-start gap-1 px-4 py-3.5 text-sm [&_button]:text-danger [&_button]:cursor-pointer [&_button:hover]:text-[#f2626a] [&_button:disabled]:opacity-45">{children}</PanelBlock>;
}

/** The subject in a panel's centred title: a small icon or avatar, then the name. */
export function PanelTitle({ lead, children }: { lead?: ReactNode; children: ReactNode }) {
  return (
    <span className="inline-flex max-w-full items-center gap-1.5 align-middle">
      {lead}
      <span className="truncate">{children}</span>
    </span>
  );
}

/** Reads and writes the selected row in ?id=, so a panel survives a reload and can be linked. */
export function usePanelId(): [string | null, (id: string | null) => void] {
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const navigate = useNavigate();
  const id = typeof search.id === "string" && search.id ? search.id : null;
  const set = (next: string | null) =>
    void navigate({
      to: ".",
      search: ((prev: Record<string, unknown>) => {
        const { id: _drop, ...rest } = prev;
        void _drop;
        return next ? { ...rest, id: next } : rest;
      }) as never,
      replace: true,
    });
  return [id, set];
}

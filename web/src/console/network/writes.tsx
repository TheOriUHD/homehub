// Changing the switch through HomeHub. Every change is shown as the exact
// sentence first and only sent once a person confirms it (DESIGN §5.9).
// Port and network changes are staged on the switch: it undoes them by itself
// unless HomeHub re-reads the switch, sees the change working and keeps it.
// The strip at the top of every Network page follows that until it ends.
//
// The uplink, HomeHub's own port and the management VLAN never change from
// here (§5.11): HomeHub's backend refuses them and the UI shows them locked.
import { useEffect, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { CircleCheck, CircleX, Loader2, Lock, RotateCcw } from "lucide-react";
import { useAuth } from "@/lib/auth";
import { cn } from "@/lib/utils";
import { ConfirmDialog } from "@/ui/confirm";
import { useToast } from "@/ui/toast";
import { useSwitchInstance } from "./api";
import { toMs, type Port, type SwitchModel } from "./model";

// ---- shapes (until schema.d.ts carries them) --------------------------------------

export type ChangeState =
  | "applying"
  | "verifying"
  | "kept"
  | "undoing"
  | "undone"
  | "discarded"
  | "failed";

export interface SwChange {
  id: string | number;
  action:
    | "port-enabled"
    | "port-vlans"
    | "port-description"
    | "port-rules"
    | "pin"
    | "unpin"
    | "block"
    | "unblock"
    | string;
  what: string;
  port: number | null;
  via: "mcp" | "rules";
  state: ChangeState;
  message?: string;
  startedAt: string | number;
  expiresAt: string | number | null;
  finishedAt: string | number | null;
  by?: string;
}

export interface SwPending {
  change: SwChange | null;
  last: SwChange | null;
}

export interface SwWritable {
  allowed: boolean;
  reason?: string | null;
  uplinkPort?: number | null;
  homehubPort?: number | null;
  managementVlan?: number | null;
}

export class WriteError extends Error {
  status: number;
  code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

async function post<T>(
  path: string,
  body: Record<string, unknown>,
): Promise<T> {
  const res = await fetch(`/api${path}`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify({ ...body, confirm: true }),
  });
  let data: unknown = null;
  try {
    data = await res.json();
  } catch {
    /* empty body */
  }
  if (!res.ok) {
    const e = (data ?? {}) as { code?: string; message?: string };
    throw new WriteError(
      res.status,
      e.code ?? "unknown",
      e.message ?? `request failed (${res.status})`,
    );
  }
  return data as T;
}

// ---- who may change what ----------------------------------------------------------

/** configure on the switch (aliases, wake, locate, fan) or on one of its ports. */
export function useCanWrite(swId: string | undefined) {
  const { can } = useAuth();
  return {
    switch: !!swId && can(`switchui/${swId}`, "configure"),
    port: (n: number) =>
      !!swId && can(`switchui/${swId}/port/${n}`, "configure"),
  };
}

export function writableOf(model: SwitchModel): SwWritable | null {
  return (
    ((model.overview as unknown as { writable?: SwWritable }).writable ??
      null) ||
    null
  );
}

/** Why a port must be changed in the switch's own UI, or null when HomeHub may change it. */
export function portLock(
  model: SwitchModel,
  port: Port,
  t: (k: string, o?: Record<string, unknown>) => string,
): string | null {
  const w = writableOf(model);
  if (!w) return t("console.network.write.lockUnknown");
  if (!w.allowed) return w.reason || t("console.network.write.lockOff");
  if (w.uplinkPort === port.number || (w.uplinkPort == null && port.isUplink))
    return t("console.network.write.lockUplink");
  if (w.homehubPort === port.number)
    return t("console.network.write.lockHomehub");
  return null;
}

/** "Locked: ... Change this in the switch's own UI." */
export function LockNote({ reason }: { reason: string }) {
  const { t } = useTranslation();
  return (
    <p className="text-fg-muted flex items-start gap-2 text-sm">
      <Lock className="text-fg-faint mt-0.5 size-4 shrink-0" />
      <span>
        {reason} {t("console.network.write.ownUi")}
      </span>
    </p>
  );
}

// ---- pending change -----------------------------------------------------------------

const ACTIVE: ChangeState[] = ["applying", "verifying", "undoing"];

export function usePending() {
  const { sw } = useSwitchInstance();
  const id = sw?.id;
  const q = useQuery({
    queryKey: ["switch", id, "pending"],
    queryFn: async () => {
      const res = await fetch(
        `/api/switch/${encodeURIComponent(id!)}/pending`,
        { credentials: "same-origin" },
      );
      if (!res.ok)
        throw new WriteError(
          res.status,
          "unknown",
          `request failed (${res.status})`,
        );
      return (await res.json()) as SwPending;
    },
    enabled: !!id,
    refetchInterval: (query) =>
      query.state.data?.change && ACTIVE.includes(query.state.data.change.state)
        ? 2_000
        : 15_000,
  });
  return { id, pending: q.data };
}

/** The strip on every Network page while a staged change runs, and a while after it ends. */
export function PendingStrip() {
  const { t } = useTranslation();
  const { id, pending } = usePending();
  const qc = useQueryClient();
  const toast = useToast();
  const [now, setNow] = useState(() => Date.now());
  const change = pending?.change ?? pending?.last ?? null;
  const active = !!change && ACTIVE.includes(change.state);
  useEffect(() => {
    if (!active) return;
    const tick = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(tick);
  }, [active]);
  // When a change ends, the switch's state changed: read it again.
  const finished = change?.finishedAt ? toMs(change.finishedAt) : undefined;
  useEffect(() => {
    if (finished) void qc.invalidateQueries({ queryKey: ["switch", id] });
  }, [finished, id, qc]);
  const discard = useMutation({
    mutationFn: () =>
      post(`/switch/${encodeURIComponent(id!)}/pending/discard`, {}),
    onSuccess: () =>
      void qc.invalidateQueries({ queryKey: ["switch", id, "pending"] }),
    onError: (e) =>
      toast("error", e instanceof Error ? e.message : t("common.unknownError")),
  });
  if (!change) return null;
  // A finished change stays on the strip for a minute.
  if (!active && Date.now() - (finished ?? 0) > 60_000) return null;
  const expires = toMs(change.expiresAt ?? undefined);
  const left = expires ? Math.max(0, Math.round((expires - now) / 1000)) : null;
  const good = change.state === "kept";
  const bad =
    change.state === "undone" ||
    change.state === "failed" ||
    change.state === "discarded";
  return (
    <div
      role="status"
      className={cn(
        "flex shrink-0 items-center gap-3 border-b px-4 py-2 text-sm lg:px-5",
        active
          ? "border-brand/40 bg-brand/10"
          : good
            ? "border-online/30 bg-online/10"
            : "border-warn/30 bg-warn/10",
      )}
    >
      {active ? (
        <Loader2 className="text-brand size-4 shrink-0 animate-spin" />
      ) : good ? (
        <CircleCheck className="text-online size-4 shrink-0" />
      ) : (
        <CircleX className="text-warn size-4 shrink-0" />
      )}
      <span className="text-fg min-w-0 truncate">{change.what}</span>
      <span
        className={cn(
          "shrink-0",
          active ? "text-brand" : good ? "text-online" : "text-warn",
        )}
      >
        {t(`console.network.write.state.${change.state}`)}
      </span>
      {active && left != null && (
        <span className="text-fg-muted shrink-0 tabular-nums">
          {t("console.network.write.undoIn", { s: left })}
        </span>
      )}
      {(bad || active) && change.message && (
        <span className="text-fg-muted min-w-0 truncate">{change.message}</span>
      )}
      <span className="flex-1" />
      {active && change.via === "rules" && (
        <button
          type="button"
          className="u-btn-ghost h-7 shrink-0 px-2.5"
          disabled={discard.isPending}
          onClick={() => discard.mutate()}
        >
          <RotateCcw className="size-3.5" />
          {t("console.network.write.undoNow")}
        </button>
      )}
    </div>
  );
}

// ---- sending one change -------------------------------------------------------------

export interface WriteRequest {
  /** Dialog title: "Turn off Port 4". */
  title: string;
  /** The exact change, as sentences. */
  lines: string[];
  /** What it may break, in red. */
  risks?: string[];
  path: string;
  body: Record<string, unknown>;
  /** Staged on the switch, with automatic undo. */
  staged: boolean;
  confirmLabel: string;
  danger?: boolean;
  onDone?: () => void;
}

/**
 * useWrite: `ask(request)` opens the confirmation with the exact change; on
 * confirm it sends it, refreshes what it touched and reports the outcome.
 * Render `dialog` once in the component.
 */
export function useWrite(swId: string | undefined) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const toast = useToast();
  const [req, setReq] = useState<WriteRequest | null>(null);
  const [error, setError] = useState<string | null>(null);
  const m = useMutation({
    mutationFn: (r: WriteRequest) =>
      post<{ message?: string }>(
        `/switch/${encodeURIComponent(swId!)}${r.path}`,
        r.body,
      ),
    onSuccess: (data, r) => {
      setReq(null);
      void qc.invalidateQueries({ queryKey: ["switch", swId] });
      toast(
        "success",
        r.staged
          ? t("console.network.write.staged")
          : data?.message || t("console.network.write.done"),
      );
      r.onDone?.();
    },
    onError: (e) => {
      if (e instanceof WriteError && e.code === "switch_busy")
        setError(t("console.network.write.busy"));
      else if (e instanceof WriteError && e.code === "switch_guard")
        setError(`${e.message}`);
      else if (e instanceof WriteError && e.status === 403)
        setError(t("console.network.write.forbidden"));
      else setError(e instanceof Error ? e.message : t("common.unknownError"));
    },
  });
  const body: ReactNode = req && (
    <div className="space-y-3">
      <ul className="text-fg space-y-1 text-sm">
        {req.lines.map((l) => (
          <li key={l}>{l}</li>
        ))}
      </ul>
      {req.risks?.map((r) => (
        <p key={r} className="text-danger text-sm">
          {r}
        </p>
      ))}
      <p className="text-fg-muted text-xs">
        {req.staged
          ? t("console.network.write.stagedHint")
          : t("console.network.write.immediateHint")}
      </p>
    </div>
  );
  const dialog = (
    <ConfirmDialog
      open={!!req}
      onOpenChange={(o) => {
        if (!o) {
          setReq(null);
          setError(null);
        }
      }}
      title={req?.title ?? ""}
      body={body}
      confirmLabel={req?.confirmLabel ?? ""}
      tone={req?.danger ? "danger" : "primary"}
      loading={m.isPending}
      error={error}
      onConfirm={() => req && m.mutate(req)}
    />
  );
  return {
    ask: (r: WriteRequest) => {
      setError(null);
      setReq(r);
    },
    dialog,
    busy: m.isPending,
  };
}

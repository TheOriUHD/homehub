import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { AlertTriangle, Plus, Power, Trash2 } from "lucide-react";
import { api, isApiError, unwrap, type ApiSchemas } from "@/lib/api";
import { Button } from "@/ui/button";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { PageLoader } from "@/ui/misc";
import { EmptyState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useToast } from "@/ui/toast";
import { CopyIconButton, ToolCard } from "../kit";

/**
 * Wake-on-LAN. Two ways to wake a machine: from a saved target (a named
 * MAC + broadcast/port kept server-side) or a one-off "quick wake" that
 * fires a magic packet without saving anything. MAC format is validated in
 * the browser for instant feedback; the server validates again and is the
 * authority, and its 400s surface inline just like the local checks.
 */

type WolTarget = ApiSchemas["WolTarget"];

const DEFAULT_BROADCAST = "255.255.255.255";
const DEFAULT_PORT = "9";

// Six hex pairs joined by ":" or "-" (mixed separators are rejected below).
const MAC_RE = /^([0-9a-fA-F]{2}([:-])){5}[0-9a-fA-F]{2}$/;

function macError(t: TFunction, raw: string): string | null {
  const mac = raw.trim();
  if (!mac) return t("tools.utility.wol.errorMacEmpty");
  if (!MAC_RE.test(mac)) return t("tools.utility.wol.errorMacInvalid");
  // Guard against a mixed "AA:BB-CC" that the alternation above would allow.
  if (mac.includes(":") && mac.includes("-")) return t("tools.utility.wol.errorMacMixed");
  return null;
}

/** Validate an optional port; empty means "use the default". */
function portError(t: TFunction, raw: string): string | null {
  const v = raw.trim();
  if (!v) return null;
  if (!/^\d+$/.test(v)) return t("tools.utility.wol.errorPortNumber");
  const n = Number(v);
  if (n < 1 || n > 65535) return t("tools.utility.wol.errorPortRange");
  return null;
}

const msgOf = (e: unknown) => (isApiError(e) ? e.message : String(e));

interface WakeVars {
  key: string; // "quick" for the one-off form, otherwise the target id
  label: string;
  body: { targetId?: string; mac?: string; broadcast?: string; port?: number };
}

// A small inline error banner, used wherever an action can fail.
function InlineError({ message }: { message: string }) {
  return (
    <div
      role="alert"
      className="bg-danger-soft text-danger-soft-fg mt-3 flex items-start gap-2 rounded-md px-3 py-2 text-sm"
    >
      <AlertTriangle className="mt-0.5 size-4 shrink-0" />
      <span className="min-w-0">{message}</span>
    </div>
  );
}

export default function Tool() {
  const { t } = useTranslation();
  const toast = useToast();
  const qc = useQueryClient();

  const targets = useQuery({
    queryKey: ["wol", "targets"],
    queryFn: async () => unwrap(await api.GET("/tools/wol/targets")),
  });

  const invalidate = () => void qc.invalidateQueries({ queryKey: ["wol"] });

  // ---- shared wake mutation (saved targets + quick wake) -------------------
  const [listError, setListError] = useState<string | null>(null);
  const [quickError, setQuickError] = useState<string | null>(null);

  const wake = useMutation({
    mutationFn: async (v: WakeVars) => unwrap(await api.POST("/tools/wol/wake", { body: v.body })),
    onMutate: (v) => {
      if (v.key === "quick") setQuickError(null);
      else setListError(null);
    },
    onSuccess: (_res, v) => toast("success", t("tools.utility.wol.sent", { name: v.label })),
    onError: (err, v) => {
      const m = msgOf(err);
      if (v.key === "quick") setQuickError(m);
      else setListError(m);
      toast("error", m);
    },
  });
  const isWaking = (key: string) => wake.isPending && wake.variables?.key === key;

  // ---- delete a saved target ----------------------------------------------
  const remove = useMutation({
    mutationFn: async (id: string) => unwrap(await api.DELETE("/tools/wol/targets/{id}", { params: { path: { id } } })),
    onSuccess: () => invalidate(),
    onError: (err) => {
      const m = msgOf(err);
      setListError(m);
      toast("error", m);
    },
  });

  // ---- add-target form -----------------------------------------------------
  const [name, setName] = useState("");
  const [mac, setMac] = useState("");
  const [broadcast, setBroadcast] = useState("");
  const [port, setPort] = useState("");
  const [addTouched, setAddTouched] = useState(false);
  const [addError, setAddError] = useState<string | null>(null);

  const addNameErr = name.trim() ? null : t("tools.utility.wol.errorName");
  const addMacErr = macError(t, mac);
  const addPortErr = portError(t, port);
  const addValid = !addNameErr && !addMacErr && !addPortErr;

  const create = useMutation({
    mutationFn: async () => {
      const body: { name: string; mac: string; broadcast?: string; port?: number } = {
        name: name.trim(),
        mac: mac.trim(),
      };
      if (broadcast.trim()) body.broadcast = broadcast.trim();
      if (port.trim()) body.port = Number(port.trim());
      return unwrap(await api.POST("/tools/wol/targets", { body }));
    },
    onSuccess: (created) => {
      toast("success", t("tools.utility.wol.saved", { name: created.name }));
      setName("");
      setMac("");
      setBroadcast("");
      setPort("");
      setAddTouched(false);
      setAddError(null);
      invalidate();
    },
    onError: (err) => {
      const m = msgOf(err);
      setAddError(m);
      toast("error", m);
    },
  });

  const submitAdd = () => {
    setAddTouched(true);
    setAddError(null);
    if (!addValid) return;
    create.mutate();
  };

  // ---- quick-wake form -----------------------------------------------------
  const [qMac, setQMac] = useState("");
  const [qBroadcast, setQBroadcast] = useState("");
  const [qPort, setQPort] = useState("");
  const [qTouched, setQTouched] = useState(false);

  const qMacErr = macError(t, qMac);
  const qPortErr = portError(t, qPort);

  const submitQuick = () => {
    setQTouched(true);
    setQuickError(null);
    if (qMacErr || qPortErr) return;
    const body: WakeVars["body"] = { mac: qMac.trim() };
    if (qBroadcast.trim()) body.broadcast = qBroadcast.trim();
    if (qPort.trim()) body.port = Number(qPort.trim());
    wake.mutate({ key: "quick", label: qMac.trim().toUpperCase(), body });
  };

  const list = targets.data ?? [];

  return (
    <div className="space-y-4">
      {/* -------- Saved targets -------- */}
      <ToolCard
        title={t("tools.utility.wol.savedDevices")}
        right={list.length > 0 ? <span className="text-fg-muted text-xs tabular-nums">{list.length}</span> : undefined}
        className="overflow-hidden"
      >
        {targets.isLoading ? (
          <PageLoader className="py-10" />
        ) : targets.isError ? (
          <InlineError message={msgOf(targets.error)} />
        ) : list.length === 0 ? (
          <EmptyState className="py-4" title={t("tools.utility.wol.empty")} />
        ) : (
          <div className="border-edge -mx-4 -mb-4 border-t">
            <Table>
              <THead>
                <TR>
                  <TH>{t("common.name")}</TH>
                  <TH>{t("tools.utility.wol.macAddress")}</TH>
                  <TH>{t("tools.utility.wol.broadcast")}</TH>
                  <TH className="text-right">{t("tools.utility.wol.port")}</TH>
                  <TH />
                </TR>
              </THead>
              <TBody>
                  {list.map((tgt) => (
                    <TargetRow
                      key={tgt.id}
                      target={tgt}
                      waking={isWaking(tgt.id)}
                      deleting={remove.isPending && remove.variables === tgt.id}
                      onWake={() =>
                        wake.mutate({ key: tgt.id, label: tgt.name, body: { targetId: tgt.id } })
                      }
                      onDelete={() => remove.mutate(tgt.id)}
                    />
                  ))}
              </TBody>
            </Table>
          </div>
        )}
        {listError && <InlineError message={listError} />}
      </ToolCard>

      {/* -------- Add a device -------- */}
      <ToolCard
        title={t("tools.utility.wol.addDevice")}
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            submitAdd();
          }}
          className="grid grid-cols-1 gap-3 sm:grid-cols-2"
        >
          <div className="sm:col-span-2">
            <Field label={t("tools.utility.wol.deviceName")} error={addTouched ? addNameErr : null}>
              {(p) => (
                <Input
                  {...p}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="NAS · gaming-pc · living-room-tv"
                  autoComplete="off"
                />
              )}
            </Field>
          </div>
          <div className="sm:col-span-2">
            <Field
              label={t("tools.utility.wol.macAddress")}
              error={addTouched ? addMacErr : null}
              hint={addTouched && addMacErr ? undefined : t("tools.utility.wol.macHint")}
            >
              {(p) => (
                <Input
                  {...p}
                  value={mac}
                  onChange={(e) => setMac(e.target.value)}
                  placeholder="AA:BB:CC:DD:EE:FF"
                  spellCheck={false}
                  autoComplete="off"
                  autoCapitalize="characters"
                  className="font-mono"
                />
              )}
            </Field>
          </div>
          <Field label={t("tools.utility.wol.broadcast")} optional={t("common.optional")}>
            {(p) => (
              <Input
                {...p}
                value={broadcast}
                onChange={(e) => setBroadcast(e.target.value)}
                placeholder={DEFAULT_BROADCAST}
                spellCheck={false}
                autoComplete="off"
                className="font-mono"
              />
            )}
          </Field>
          <Field label={t("tools.utility.wol.port")} optional={t("common.optional")} error={addTouched ? addPortErr : null}>
            {(p) => (
              <Input
                {...p}
                value={port}
                onChange={(e) => setPort(e.target.value)}
                placeholder={DEFAULT_PORT}
                inputMode="numeric"
                autoComplete="off"
                className="font-mono"
              />
            )}
          </Field>
          <div className="flex justify-end sm:col-span-2">
            <Button type="submit" variant="primary" loading={create.isPending}>
              <Plus className="size-4" />
              {t("tools.utility.wol.addDeviceButton")}
            </Button>
          </div>
        </form>
        {addError && <InlineError message={addError} />}
      </ToolCard>

      {/* -------- Quick wake -------- */}
      <ToolCard
        title={t("tools.utility.wol.quickWake")}
      >
        <p className="text-fg-muted mb-3 text-xs">
          {t("tools.utility.wol.quickHint", { broadcast: DEFAULT_BROADCAST, port: DEFAULT_PORT })}
        </p>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            submitQuick();
          }}
          className="flex flex-col gap-3 sm:flex-row sm:items-start"
        >
          <div className="min-w-0 flex-1">
            <Field
              label={t("tools.utility.wol.macAddress")}
              error={qTouched ? qMacErr : null}
              hint={qTouched && qMacErr ? undefined : t("tools.utility.wol.macHintShort")}
            >
              {(p) => (
                <Input
                  {...p}
                  value={qMac}
                  onChange={(e) => setQMac(e.target.value)}
                  placeholder="AA:BB:CC:DD:EE:FF"
                  spellCheck={false}
                  autoComplete="off"
                  autoCapitalize="characters"
                  className="font-mono"
                />
              )}
            </Field>
          </div>
          <div className="sm:w-40">
            <Field label={t("tools.utility.wol.broadcast")} optional={t("common.optional")}>
              {(p) => (
                <Input
                  {...p}
                  value={qBroadcast}
                  onChange={(e) => setQBroadcast(e.target.value)}
                  placeholder={DEFAULT_BROADCAST}
                  spellCheck={false}
                  autoComplete="off"
                  className="font-mono"
                />
              )}
            </Field>
          </div>
          <div className="sm:w-24">
            <Field label={t("tools.utility.wol.port")} optional={t("common.optional")} error={qTouched ? qPortErr : null}>
              {(p) => (
                <Input
                  {...p}
                  value={qPort}
                  onChange={(e) => setQPort(e.target.value)}
                  placeholder={DEFAULT_PORT}
                  inputMode="numeric"
                  autoComplete="off"
                  className="font-mono"
                />
              )}
            </Field>
          </div>
          <div className="sm:mt-6">
            <Button
              type="submit"
              variant="primary"
              loading={isWaking("quick")}
              className="w-full sm:w-auto"
            >
              <Power className="size-4" />
              {t("tools.utility.wol.wakeNow")}
            </Button>
          </div>
        </form>
        {quickError && <InlineError message={quickError} />}
      </ToolCard>
    </div>
  );
}

// --------------------------------------------------------------------------

function TargetRow({
  target,
  waking,
  deleting,
  onWake,
  onDelete,
}: {
  target: WolTarget;
  waking: boolean;
  deleting: boolean;
  onWake: () => void;
  onDelete: () => void;
}) {
  const { t } = useTranslation();
  return (
    <TR>
      <TD className="text-fg font-medium">{target.name}</TD>
      <TD className="text-fg-muted font-mono text-xs">
        <span className="flex items-center gap-1">
          {target.mac}
          <CopyIconButton value={target.mac} label={t("tools.utility.wol.copyMac")} />
        </span>
      </TD>
      <TD className="text-fg-muted font-mono text-xs">{target.broadcast}</TD>
      <TD className="text-fg-muted text-right font-mono text-xs">{target.port}</TD>
      <TD className="w-px whitespace-nowrap">
        <div className="flex items-center justify-end gap-1">
          <Button size="sm" loading={waking} onClick={onWake}>
            <Power className="size-4" />
            {t("tools.utility.wol.wake")}
          </Button>
          <Button
            size="icon"
            variant="danger-ghost"
            onClick={onDelete}
            disabled={deleting}
            aria-label={t("tools.utility.wol.deleteName", { name: target.name })}
            title={t("common.delete")}
          >
            <Trash2 className="size-4" />
          </Button>
        </div>
      </TD>
    </TR>
  );
}

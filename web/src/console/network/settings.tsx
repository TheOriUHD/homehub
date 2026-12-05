// The changes HomeHub may make on the switch, as the switch UI offers them:
// the port drawer's Settings tab (src/components/PortSettings.tsx, without the
// speed, duplex, flow control, EEE and isolation HomeHub cannot set), the
// client's name and Wake-on-LAN, the locate LED and the fan. Each one goes
// through useWrite, which shows the exact change before sending it.
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Fan, Lightbulb, Power } from "lucide-react";
import { cn } from "@/lib/utils";
import { CheckRow, DetailSection, RadioRow, Segmented, SidePanel } from "../ui";
import type { ClientEntry, Port, SwitchModel } from "./model";
import {
  LockNote,
  portLock,
  useCanWrite,
  useWrite,
  writableOf,
} from "./writes";

const sameSet = (a: number[], b: number[]) =>
  a.length === b.length && a.every((x) => b.includes(x));

// ---- port settings --------------------------------------------------------------------

export function PortSettings({
  swId,
  model,
  port,
}: {
  swId: string;
  model: SwitchModel;
  port: Port;
}) {
  const { t } = useTranslation();
  const write = useWrite(swId);
  const lock = portLock(model, port, t);
  const mgmt = writableOf(model)?.managementVlan ?? model.managementVlan;
  const curNative = port.vlans.find((v) => !v.tagged)?.id ?? port.pvid ?? null;
  const curTagged = port.vlans.filter((v) => v.tagged).map((v) => v.id);

  const [name, setName] = useState(port.description);
  const [enabled, setEnabled] = useState(port.enabled);
  const [native, setNative] = useState<number | null>(curNative);
  const [tagged, setTagged] = useState<number[]>(curTagged);
  // A new read of the switch resets the form to what the switch has now.
  useEffect(() => {
    setName(port.description);
    setEnabled(port.enabled);
    setNative(curNative);
    setTagged(curTagged);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    port.number,
    port.description,
    port.enabled,
    curNative,
    curTagged.join(","),
  ]);

  if (lock)
    return (
      <DetailSection collapsible={false}>
        <LockNote reason={lock} />
      </DetailSection>
    );

  const vname = (id: number) => `${model.vlanName(id)} (${id})`;
  const devices = port.macs.length;
  // The management VLAN never moves: it stays where it is on this port.
  const mgmtNative = mgmt != null && curNative === mgmt;
  const mgmtTagged = mgmt != null && curTagged.includes(mgmt);
  const vlanChanged = native !== curNative || !sameSet(tagged, curTagged);

  return (
    <>
      <DetailSection
        title={t("console.network.settings.name")}
        collapsible={false}
      >
        <div className="flex gap-2">
          <input
            className="u-input"
            value={name}
            maxLength={64}
            placeholder={port.defaultName}
            onChange={(e) => setName(e.target.value)}
            aria-label={t("console.network.settings.name")}
          />
          <button
            type="button"
            className="u-btn-primary shrink-0"
            disabled={name.trim() === port.description}
            onClick={() =>
              write.ask({
                title: t("console.network.settings.renameTitle", {
                  port: port.defaultName,
                }),
                lines: [
                  name.trim()
                    ? t("console.network.settings.renameLine", {
                        port: port.defaultName,
                        name: name.trim(),
                      })
                    : t("console.network.settings.renameClear", {
                        port: port.defaultName,
                      }),
                ],
                path: `/ports/${port.number}/description`,
                body: { description: name.trim() },
                staged: true,
                confirmLabel: t("console.network.settings.apply"),
              })
            }
          >
            {t("console.network.settings.save")}
          </button>
        </div>
      </DetailSection>

      <DetailSection
        title={t("console.network.settings.state")}
        collapsible={false}
      >
        <div className="flex gap-6">
          <RadioRow
            name={`port-${port.number}-state`}
            checked={enabled}
            onChange={() => setEnabled(true)}
            label={t("console.network.port.active")}
          />
          <RadioRow
            name={`port-${port.number}-state`}
            checked={!enabled}
            onChange={() => setEnabled(false)}
            label={t("console.network.port.disabledWord")}
          />
        </div>
        <button
          type="button"
          className={cn(
            "mt-3 w-full",
            enabled ? "u-btn-primary" : "u-btn-danger",
          )}
          disabled={enabled === port.enabled}
          onClick={() =>
            write.ask({
              title: enabled
                ? t("console.network.settings.onTitle", { port: port.name })
                : t("console.network.settings.offTitle", { port: port.name }),
              lines: [
                enabled
                  ? t("console.network.settings.onLine", { port: port.name })
                  : t("console.network.settings.offLine", { port: port.name }),
              ],
              risks:
                !enabled && devices
                  ? [t("console.network.settings.offRisk", { count: devices })]
                  : undefined,
              path: `/ports/${port.number}/enabled`,
              body: { enabled },
              staged: true,
              danger: !enabled,
              confirmLabel: enabled
                ? t("console.network.settings.turnOn")
                : t("console.network.settings.turnOff"),
            })
          }
        >
          {t("console.network.settings.apply")}
        </button>
      </DetailSection>

      <DetailSection
        title={t("console.network.settings.vlans")}
        collapsible={false}
      >
        <label className="text-fg/85 mb-1.5 block text-sm">
          {t("console.network.panel.nativeVlan")}
        </label>
        <div className="nw-select nw-select--full mb-3">
          <select
            value={native ?? ""}
            disabled={mgmtNative}
            onChange={(e) => {
              const v = e.target.value === "" ? null : Number(e.target.value);
              setNative(v);
              if (v != null) setTagged((x) => x.filter((id) => id !== v));
            }}
          >
            <option value="">{t("console.network.settings.noNative")}</option>
            {model.vlans
              .filter((v) => v.id !== mgmt || mgmtNative)
              .map((v) => (
                <option key={v.id} value={v.id}>
                  {vname(v.id)}
                </option>
              ))}
          </select>
        </div>
        <p className="text-fg/85 mb-1 text-sm">
          {t("console.network.panel.tagged")}
        </p>
        {model.vlans
          .filter((v) => v.id !== native)
          .map((v) => {
            const locked = v.id === mgmt;
            return (
              <CheckRow
                key={v.id}
                checked={tagged.includes(v.id)}
                disabled={locked}
                onChange={(on) =>
                  setTagged((x) =>
                    on ? [...x, v.id] : x.filter((id) => id !== v.id),
                  )
                }
                label={
                  locked
                    ? `${vname(v.id)} · ${t("console.network.settings.mgmtLocked")}`
                    : vname(v.id)
                }
              />
            );
          })}
        {(mgmtNative || mgmtTagged || mgmt != null) && (
          <p className="text-fg-faint mt-2 text-xs">
            {t("console.network.settings.mgmtHint", { vlan: mgmt })}
          </p>
        )}
        <button
          type="button"
          className="u-btn-primary mt-3 w-full"
          disabled={!vlanChanged || native == null}
          onClick={() =>
            write.ask({
              title: t("console.network.settings.vlanTitle", {
                port: port.name,
              }),
              lines: [
                t("console.network.settings.vlanNative", {
                  vlan: native != null ? vname(native) : "–",
                }),
                t("console.network.settings.vlanTagged", {
                  vlans: tagged.length ? tagged.map(vname).join(", ") : "–",
                }),
              ],
              risks:
                native !== curNative && devices
                  ? [t("console.network.settings.vlanRisk", { count: devices })]
                  : undefined,
              path: `/ports/${port.number}/vlans`,
              body: { native, tagged },
              staged: true,
              confirmLabel: t("console.network.settings.apply"),
            })
          }
        >
          {t("console.network.settings.apply")}
        </button>
      </DetailSection>
      {write.dialog}
    </>
  );
}

// ---- a client ------------------------------------------------------------------------

export function ClientActions({
  swId,
  model,
  client,
}: {
  swId: string;
  model: SwitchModel;
  client: ClientEntry;
}) {
  const { t } = useTranslation();
  const can = useCanWrite(swId);
  const write = useWrite(swId);
  const id = model.identify(client.mac);
  const current = id.source === "alias" ? id.name : "";
  const [name, setName] = useState(current);
  useEffect(() => setName(current), [current, client.mac]);
  if (!can.switch) return null;
  return (
    <DetailSection
      title={t("console.network.settings.client")}
      collapsible={false}
    >
      <label className="text-fg/85 mb-1.5 block text-sm">
        {t("console.network.settings.clientName")}
      </label>
      <div className="flex gap-2">
        <input
          className="u-input"
          value={name}
          maxLength={64}
          placeholder={id.name}
          onChange={(e) => setName(e.target.value)}
          aria-label={t("console.network.settings.clientName")}
        />
        <button
          type="button"
          className="u-btn-primary shrink-0"
          disabled={name.trim() === current}
          onClick={() =>
            write.ask({
              title: t("console.network.settings.aliasTitle"),
              lines: [
                name.trim()
                  ? t("console.network.settings.aliasLine", {
                      mac: client.mac,
                      name: name.trim(),
                    })
                  : t("console.network.settings.aliasClear", {
                      mac: client.mac,
                    }),
              ],
              path: "/aliases",
              body: { mac: client.mac, name: name.trim() },
              staged: false,
              confirmLabel: t("console.network.settings.save"),
            })
          }
        >
          {t("console.network.settings.save")}
        </button>
      </div>
      <p className="text-fg-faint mt-1.5 text-xs">
        {t("console.network.settings.aliasHint")}
      </p>
      <button
        type="button"
        className="u-btn-outline mt-4 w-full"
        onClick={() =>
          write.ask({
            title: t("console.network.settings.wakeTitle", { name: id.name }),
            lines: [
              t("console.network.settings.wakeLine", {
                name: id.name,
                mac: client.mac,
              }),
            ],
            path: "/wake",
            body: { mac: client.mac },
            staged: false,
            confirmLabel: t("console.network.settings.wake"),
          })
        }
      >
        <Power className="size-4" />
        {t("console.network.settings.wake")}
      </button>
      {write.dialog}
    </DetailSection>
  );
}

// ---- the switch itself ---------------------------------------------------------------

export function LocateButton({ swId, name }: { swId: string; name: string }) {
  const { t } = useTranslation();
  const can = useCanWrite(swId);
  const write = useWrite(swId);
  if (!can.switch) return null;
  return (
    <>
      <button
        type="button"
        className="u-btn-ghost w-full"
        onClick={() =>
          write.ask({
            title: t("console.network.settings.locateTitle"),
            lines: [t("console.network.settings.locateLine", { name, s: 60 })],
            path: "/locate",
            body: { seconds: 60 },
            staged: false,
            confirmLabel: t("console.network.settings.locate"),
          })
        }
      >
        <Lightbulb className="size-4" />
        {t("console.network.settings.locate")}
      </button>
      {write.dialog}
    </>
  );
}

type FanMode = "auto" | "full" | "fixed";
type FanProfile = "quiet" | "balanced" | "cool";

export function FanButton({
  swId,
  model,
}: {
  swId: string;
  model: SwitchModel;
}) {
  const { t } = useTranslation();
  const can = useCanWrite(swId);
  const [open, setOpen] = useState(false);
  const fan = model.overview.fan;
  if (!can.switch || !fan?.present) return null;
  return (
    <>
      <button
        type="button"
        className="u-link inline-flex items-center gap-1 text-xs"
        onClick={() => setOpen(true)}
      >
        <Fan className="size-3.5" />
        {t("console.network.fan.settings")}
      </button>
      {open && (
        <FanPanel swId={swId} model={model} onClose={() => setOpen(false)} />
      )}
    </>
  );
}

function FanPanel({
  swId,
  model,
  onClose,
}: {
  swId: string;
  model: SwitchModel;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const write = useWrite(swId);
  const fan = model.overview.fan;
  const cfg = (fan?.config ?? {}) as {
    mode?: FanMode;
    profile?: FanProfile;
    fixed?: number;
  };
  const [mode, setMode] = useState<FanMode>(cfg.mode ?? "auto");
  const [profile, setProfile] = useState<FanProfile>(cfg.profile ?? "balanced");
  const [fixed, setFixed] = useState(cfg.fixed ?? 60);
  const changed =
    mode !== (cfg.mode ?? "auto") ||
    (mode === "auto" && profile !== cfg.profile) ||
    (mode === "fixed" && fixed !== cfg.fixed);
  const line =
    mode === "auto"
      ? t("console.network.fan.lineAuto", {
          profile: t(`console.network.fan.profile.${profile}`),
        })
      : mode === "full"
        ? t("console.network.fan.lineFull")
        : t("console.network.fan.lineFixed", { pct: fixed });
  return (
    <SidePanel open onClose={onClose} title={t("console.network.fan.title")}>
      <DetailSection title={t("console.network.fan.now")} collapsible={false}>
        <p className="text-fg-muted text-sm">
          {t("console.network.fan.state", {
            duty: Math.round(fan?.state?.duty ?? 0),
            c: fan?.state?.celsius != null ? fan.state.celsius.toFixed(1) : "–",
          })}
        </p>
      </DetailSection>
      <DetailSection title={t("console.network.fan.mode")} collapsible={false}>
        <Segmented
          full
          value={mode}
          onChange={setMode}
          options={[
            { value: "auto", label: t("console.network.fan.auto") },
            { value: "full", label: t("console.network.fan.full") },
            { value: "fixed", label: t("console.network.fan.fixed") },
          ]}
        />
        {mode === "auto" && (
          <div className="mt-3">
            {(["quiet", "balanced", "cool"] as FanProfile[]).map((p) => (
              <RadioRow
                key={p}
                name="fan-profile"
                checked={profile === p}
                onChange={() => setProfile(p)}
                label={t(`console.network.fan.profile.${p}`)}
              />
            ))}
          </div>
        )}
        {mode === "fixed" && (
          <label className="mt-3 flex items-center gap-3 text-sm">
            <input
              type="range"
              className="protect-range flex-1"
              min={20}
              max={100}
              step={5}
              value={fixed}
              style={{ ["--fill" as string]: `${((fixed - 20) / 80) * 100}%` }}
              onChange={(e) => setFixed(Number(e.target.value))}
            />
            <span className="text-fg w-10 text-right tabular-nums">
              {fixed}%
            </span>
          </label>
        )}
        <p className="text-fg-faint mt-3 text-xs">
          {t("console.network.fan.hint")}
        </p>
        <button
          type="button"
          className="u-btn-primary mt-3 w-full"
          disabled={!changed}
          onClick={() =>
            write.ask({
              title: t("console.network.fan.title"),
              lines: [line],
              path: "/fan",
              body:
                mode === "auto"
                  ? { mode, profile }
                  : mode === "fixed"
                    ? { mode, fixed }
                    : { mode },
              staged: false,
              confirmLabel: t("console.network.settings.apply"),
            })
          }
        >
          {t("console.network.settings.apply")}
        </button>
      </DetailSection>
      {write.dialog}
    </SidePanel>
  );
}

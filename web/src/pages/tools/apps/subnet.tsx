import { Fragment, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { AlertTriangle } from "lucide-react";
import { cn } from "@/lib/utils";
import { Badge, StatusText } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { CopyIconButton, ResultRow, ToolCard } from "../kit";

/**
 * IPv4 subnet / CIDR calculator. Everything is pure 32-bit integer math with
 * `>>> 0` so shifts stay unsigned, and every result recomputes live from the
 * single text field (a CIDR) plus an optional prefix picker. Invalid input is
 * reported inline; the component never throws.
 */

/** A message to show later: compute stays pure, translation happens at render. */
type Message = { key: string; vars?: Record<string, string | number> };

interface Detail {
  octets: number[];
  ip: number;
  prefix: number;
  mask: number;
  wildcard: number;
  network: number;
  broadcast: number;
  total: number;
  usable: number;
  firstHost: number;
  lastHost: number;
  note: "p2p" | "host" | null;
  isPrivate: boolean;
  isLoopback: boolean;
  isLinkLocal: boolean;
  scope: Scope;
  cls: { letter: string; range: string };
}

/** `label` is the fixed English text in the copied summary; `id` names the locale string. */
type Scope = { id: string; label: string };

type Calc =
  | { status: "empty" }
  | { status: "error"; message: Message }
  | { status: "ok"; data: Detail };

// ---- 32-bit helpers (unsigned throughout) --------------------------------

const u32 = (n: number) => n >>> 0;

function toInt(a: number, b: number, c: number, d: number): number {
  return u32((a << 24) | (b << 16) | (c << 8) | d);
}

function intToIp(n: number): string {
  n = u32(n);
  return `${(n >>> 24) & 255}.${(n >>> 16) & 255}.${(n >>> 8) & 255}.${n & 255}`;
}

/** Netmask for a prefix. Guards prefix 0, where `<< 32` would be a no-op. */
function maskFor(prefix: number): number {
  return prefix === 0 ? 0 : u32(0xffffffff << (32 - prefix));
}

/** Does `ip` fall inside the network a.b.c.d/prefix? */
function contains(a: number, b: number, c: number, d: number, prefix: number, ip: number): boolean {
  if (prefix === 0) return true;
  return u32((ip ^ toInt(a, b, c, d)) >>> (32 - prefix)) === 0;
}

/** Pull a trailing / leading "/nn" out of raw text (0–32), else null. */
function slashPrefixOf(text: string): number | null {
  const m = text.match(/\/\s*(\d{1,3})/);
  if (!m) return null;
  const n = Number(m[1]);
  return n >= 0 && n <= 32 ? n : null;
}

function scopeOf(ip: number): Scope {
  const table: (Scope & { nets: [number, number, number, number, number][] })[] = [
    { id: "private", label: "Private · RFC 1918", nets: [[10, 0, 0, 0, 8], [172, 16, 0, 0, 12], [192, 168, 0, 0, 16]] },
    { id: "loopback", label: "Loopback", nets: [[127, 0, 0, 0, 8]] },
    { id: "linkLocal", label: "Link-local · APIPA", nets: [[169, 254, 0, 0, 16]] },
    { id: "shared", label: "Shared · CGNAT", nets: [[100, 64, 0, 0, 10]] },
    { id: "multicast", label: "Multicast", nets: [[224, 0, 0, 0, 4]] },
    { id: "reserved", label: "Reserved · Class E", nets: [[240, 0, 0, 0, 4]] },
    { id: "thisNetwork", label: "This network", nets: [[0, 0, 0, 0, 8]] },
    {
      id: "documentation",
      label: "Documentation",
      nets: [[192, 0, 2, 0, 24], [198, 51, 100, 0, 24], [203, 0, 113, 0, 24]],
    },
  ];
  for (const row of table) if (row.nets.some((n) => contains(n[0], n[1], n[2], n[3], n[4], ip))) return row;
  return { id: "public", label: "Public · global unicast" };
}

function classOf(first: number): { letter: string; range: string } {
  if (first <= 127) return { letter: "A", range: "1.0.0.0 – 127.255.255.255" };
  if (first <= 191) return { letter: "B", range: "128.0.0.0 – 191.255.255.255" };
  if (first <= 223) return { letter: "C", range: "192.0.0.0 – 223.255.255.255" };
  if (first <= 239) return { letter: "D", range: "224.0.0.0 – 239.255.255.255" };
  return { letter: "E", range: "240.0.0.0 – 255.255.255.255" };
}

function compute(text: string, fallbackPrefix: number): Calc {
  const raw = text.trim();
  if (!raw) return { status: "empty" };

  let ipStr = raw;
  let prefix = fallbackPrefix;
  const slash = raw.indexOf("/");
  if (slash !== -1) {
    ipStr = raw.slice(0, slash).trim();
    const pStr = raw.slice(slash + 1).trim();
    // An empty prefix (mid-typing "1.2.3.4/") quietly falls back to the picker.
    if (pStr !== "") {
      if (!/^\d+$/.test(pStr)) return { status: "error", message: { key: "tools.utility.subnet.errorPrefix", vars: { value: pStr } } };
      prefix = Number(pStr);
      if (prefix > 32) return { status: "error", message: { key: "tools.utility.subnet.errorPrefixRange" } };
    }
  }

  const parts = ipStr.split(".");
  if (parts.length !== 4) return { status: "error", message: { key: "tools.utility.subnet.errorOctets" } };

  const octets: number[] = [];
  for (const part of parts) {
    if (part === "" || !/^\d+$/.test(part)) return { status: "error", message: { key: "tools.utility.subnet.errorOctet", vars: { value: part } } };
    const n = Number(part);
    if (n > 255) return { status: "error", message: { key: "tools.utility.subnet.errorOctetRange", vars: { value: n } } };
    octets.push(n);
  }

  const ip = toInt(octets[0], octets[1], octets[2], octets[3]);
  const mask = maskFor(prefix);
  const wildcard = u32(~mask);
  const network = u32(ip & mask);
  const broadcast = u32(network | wildcard);
  const total = 2 ** (32 - prefix);

  let usable: number;
  let firstHost: number;
  let lastHost: number;
  let note: Detail["note"] = null;
  if (prefix <= 30) {
    usable = total - 2;
    firstHost = u32(network + 1);
    lastHost = u32(broadcast - 1);
  } else if (prefix === 31) {
    usable = 2;
    firstHost = network;
    lastHost = broadcast;
    note = "p2p";
  } else {
    usable = 1;
    firstHost = network;
    lastHost = network;
    note = "host";
  }

  return {
    status: "ok",
    data: {
      octets,
      ip,
      prefix,
      mask,
      wildcard,
      network,
      broadcast,
      total,
      usable,
      firstHost,
      lastHost,
      note,
      isPrivate:
        contains(10, 0, 0, 0, 8, network) || contains(172, 16, 0, 0, 12, network) || contains(192, 168, 0, 0, 16, network),
      isLoopback: contains(127, 0, 0, 0, 8, network),
      isLinkLocal: contains(169, 254, 0, 0, 16, network),
      scope: scopeOf(network),
      cls: classOf(octets[0]),
    },
  };
}

// ---- small presentational pieces -----------------------------------------

function Flag({ on, label }: { on: boolean; label: string }) {
  return (
    <StatusText tone={on ? "success" : "neutral"} className={cn("text-sm", !on && "text-fg-muted")}>
      {label}
    </StatusText>
  );
}

/** 32 bits, MSB first, network bits in accent with a rule at the prefix boundary. */
function BitRow({ label, value, prefix }: { label: string; value: number; prefix: number }) {
  const bits: number[] = [];
  for (let i = 0; i < 32; i++) bits.push((value >>> (31 - i)) & 1);
  return (
    <div className="flex items-center gap-3">
      <span className="text-fg-muted w-16 shrink-0 text-xs">{label}</span>
      <div className="flex items-center overflow-x-auto pb-0.5 font-mono text-sm">
        {bits.map((b, idx) => (
          <Fragment key={idx}>
            {idx > 0 && idx % 8 === 0 && <span className="text-fg-subtle mx-1 shrink-0">.</span>}
            {prefix > 0 && prefix < 32 && idx === prefix && <span className="bg-accent/70 mx-1 h-4 w-px shrink-0" aria-hidden />}
            <span className={cn("w-3 shrink-0 text-center", idx < prefix ? "text-accent font-semibold" : "text-fg-subtle")}>{b}</span>
          </Fragment>
        ))}
      </div>
    </div>
  );
}

const PREFIXES = Array.from({ length: 33 }, (_, i) => i);
const PRESETS = ["192.168.1.0/24", "10.0.0.0/8", "172.16.5.4/22", "100.64.0.1/10", "169.254.0.0/16", "203.0.113.7/31", "8.8.8.8/32"];

export default function Tool() {
  const { t } = useTranslation();
  const [text, setText] = useState("192.168.1.10/24");
  const [prefixState, setPrefixState] = useState(24);

  const calc = useMemo(() => compute(text, prefixState), [text, prefixState]);
  const displayPrefix = slashPrefixOf(text) ?? prefixState;
  const errorText = calc.status === "error" ? t(calc.message.key, calc.message.vars) : null;

  const setPrefix = (value: string) => {
    const n = Number(value);
    setPrefixState(n);
    setText((prev) => {
      const t = prev.trim();
      const slash = t.indexOf("/");
      const ipPart = slash === -1 ? t : t.slice(0, slash);
      return `${ipPart}/${n}`;
    });
  };

  const applyPreset = (preset: string) => {
    setText(preset);
    setPrefixState(slashPrefixOf(preset) ?? 24);
  };

  return (
    <div className="space-y-4">
      <ToolCard
        title={t("tools.utility.subnet.address")}
      >
        <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
          <div className="min-w-0 flex-1">
            <Field label={t("tools.utility.subnet.inputLabel")} error={errorText} hint={t("tools.utility.subnet.inputHint")}>
              {(p) => (
                <Input
                  {...p}
                  value={text}
                  onChange={(e) => setText(e.target.value)}
                  placeholder="192.168.1.0/24"
                  spellCheck={false}
                  autoComplete="off"
                  autoCapitalize="off"
                  className="font-mono"
                />
              )}
            </Field>
          </div>
          <div className="sm:w-52">
            <label htmlFor="subnet-prefix" className="text-fg mb-1 block text-sm font-medium">
              {t("tools.utility.subnet.prefixLength")}
            </label>
            <Select value={String(displayPrefix)} onValueChange={setPrefix}>
              <SelectTrigger id="subnet-prefix">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {PREFIXES.map((n) => (
                  <SelectItem key={n} value={String(n)}>
                    /{n}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>

        <div className="mt-3 flex flex-wrap items-center gap-1.5">
          <span className="text-fg-muted mr-1 text-xs">{t("tools.utility.subnet.examples")}</span>
          {PRESETS.map((preset) => (
            <Button key={preset} size="sm" variant="ghost" className="font-mono text-xs" onClick={() => applyPreset(preset)}>
              {preset}
            </Button>
          ))}
        </div>
      </ToolCard>

      {calc.status !== "ok" ? (
        <ToolCard>
          <div className="text-fg-muted flex items-center gap-2 text-sm">
            {errorText && <AlertTriangle className="text-warning size-4 shrink-0" />}
            <span>{errorText ?? t("tools.utility.subnet.empty")}</span>
          </div>
        </ToolCard>
      ) : (
        <Results d={calc.data} />
      )}
    </div>
  );
}

function Results({ d }: { d: Detail }) {
  const { t } = useTranslation();
  const scopeLabel = t(`tools.utility.subnet.scopes.${d.scope.id}`);
  const networkCidr = `${intToIp(d.network)}/${d.prefix}`;
  // The copied summary stays in fixed English, like a config snippet.
  const summary = [
    ["CIDR", networkCidr],
    ["Network address", intToIp(d.network)],
    ["Broadcast address", intToIp(d.broadcast)],
    ["Netmask", intToIp(d.mask)],
    ["Wildcard mask", intToIp(d.wildcard)],
    ["First host", intToIp(d.firstHost)],
    ["Last host", intToIp(d.lastHost)],
    ["Usable hosts", d.usable.toLocaleString()],
    ["Total addresses", d.total.toLocaleString()],
    ["Class", d.cls.letter],
    ["Scope", d.scope.label],
  ]
    .map(([k, v]) => `${k.padEnd(18)}${v}`)
    .join("\n");

  return (
    <>
      <ToolCard
        title={t("tools.utility.subnet.networkDetails")}
        right={<CopyIconButton value={summary} label={t("tools.utility.subnet.copyDetails")} />}
      >
        <div className="border-edge bg-bg-subtle mb-4 flex flex-wrap items-center justify-between gap-3 rounded-lg border px-4 py-3">
          <div className="min-w-0">
            <div className="flex items-center gap-1.5">
              <span className="text-fg font-mono text-base font-semibold">{networkCidr}</span>
              <CopyIconButton value={networkCidr} label={t("tools.utility.subnet.copyCidr")} />
            </div>
            <p className="text-fg-muted mt-0.5 font-mono text-xs">
              {intToIp(d.firstHost)} – {intToIp(d.lastHost)}
              <span className="text-fg-subtle">
                {" · "}
                {t("tools.utility.subnet.usableHosts", { count: d.usable, n: d.usable.toLocaleString() })}
              </span>
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge>{t("tools.utility.subnet.classLabel", { letter: d.cls.letter })}</Badge>
            <Badge>{scopeLabel}</Badge>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-x-8 lg:grid-cols-2">
          <ResultRow label={t("tools.utility.subnet.networkAddress")} value={intToIp(d.network)} />
          <ResultRow label={t("tools.utility.subnet.broadcastAddress")} value={intToIp(d.broadcast)} />
          <ResultRow label={t("tools.utility.subnet.netmask")} value={intToIp(d.mask)} />
          <ResultRow label={t("tools.utility.subnet.wildcardMask")} value={intToIp(d.wildcard)} />
          <ResultRow label={t("tools.utility.subnet.firstHost")} value={intToIp(d.firstHost)} />
          <ResultRow label={t("tools.utility.subnet.lastHost")} value={intToIp(d.lastHost)} />
          <ResultRow label={t("tools.utility.subnet.totalAddresses")} value={d.total.toLocaleString()} />
          <ResultRow label={t("tools.utility.subnet.usableHostsLabel")} value={d.usable.toLocaleString()} />
          <ResultRow label={t("tools.utility.subnet.hostAddress")} value={intToIp(d.ip)} />
          <ResultRow label={t("tools.utility.subnet.prefixLength")} value={`/${d.prefix}`} />
        </div>

        {d.note && (
          <p className="text-fg-muted border-edge mt-3 border-t pt-3 text-xs">{t(`tools.utility.subnet.notes.${d.note}`)}</p>
        )}
      </ToolCard>

      <ToolCard
        title={t("tools.utility.subnet.scopeAndClass")}
      >
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
          <Flag on={d.isPrivate} label={t("tools.utility.subnet.flagPrivate")} />
          <Flag on={d.isLoopback} label={t("tools.utility.subnet.flagLoopback")} />
          <Flag on={d.isLinkLocal} label={t("tools.utility.subnet.flagLinkLocal")} />
        </div>
        <div className="mt-3 space-y-1 text-sm">
          <p className="text-fg-muted">
            <span className="text-fg-subtle">{t("tools.utility.subnet.scope")}&nbsp;&nbsp;</span>
            {scopeLabel}
          </p>
          <p className="text-fg-muted">
            <span className="text-fg-subtle">{t("tools.utility.subnet.classLabel", { letter: d.cls.letter })}&nbsp;&nbsp;</span>
            <span className="font-mono text-xs">{d.cls.range}</span>
            {" · "}
            {t(`tools.utility.subnet.classNotes.${d.cls.letter}`)}
          </p>
        </div>
      </ToolCard>

      <ToolCard
        title={t("tools.utility.subnet.binary")}
      >
        <div className="space-y-2">
          <BitRow label={t("tools.utility.subnet.bitAddress")} value={d.ip} prefix={d.prefix} />
          <BitRow label={t("tools.utility.subnet.netmask")} value={d.mask} prefix={d.prefix} />
          <BitRow label={t("tools.utility.subnet.bitNetwork")} value={d.network} prefix={d.prefix} />
        </div>
        <div className="mt-3 flex flex-wrap items-center gap-4 text-xs">
          <span className="flex items-center gap-1.5">
            <span className="bg-accent inline-block size-2.5 rounded-sm" />
            <span className="text-fg-muted">{t("tools.utility.subnet.networkBits", { prefix: d.prefix })}</span>
          </span>
          <span className="flex items-center gap-1.5">
            <span className="bg-fg-subtle inline-block size-2.5 rounded-sm" />
            <span className="text-fg-muted">{t("tools.utility.subnet.hostBits", { bits: 32 - d.prefix })}</span>
          </span>
        </div>
      </ToolCard>
    </>
  );
}

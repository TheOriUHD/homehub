import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { ChevronDown, Copy, Download, ExternalLink, FileText, Play, RotateCcw, Square } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { cn, copyText } from "@/lib/utils";
import { StatusDot, type Tone } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { TBody, TD, TH, THead, TR } from "@/ui/table";
import { useToast } from "@/ui/toast";
import {
  Dropdown,
  DropdownContent,
  DropdownItem,
  DropdownTrigger,
} from "@/ui/dropdown";
import { ToolCard } from "../kit";

/**
 * The IP scanner, in the style of Angry IP Scanner. Sweeps a range (default: the
 * server's own subnet, .1–.254) from the HomeHub server, streaming per-host
 * results as they land: alive state (grey, warning, success), hostname,
 * MAC/vendor, and which ports are open. The row list is generated up front
 * in grey and fills in live over an NDJSON stream.
 */

type Status = "pending" | "dead" | "up" | "open";

type Row = {
  ip: string;
  status: Status;
  hostname?: string;
  mac?: string;
  vendor?: string;
  rttMs?: number;
  openPorts: number[];
};

function ipToInt(ip: string): number | null {
  const m = ip.trim().match(/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/);
  if (!m) return null;
  const o = m.slice(1).map(Number);
  if (o.some((n) => n > 255)) return null;
  return ((o[0] << 24) | (o[1] << 16) | (o[2] << 8) | o[3]) >>> 0;
}

const intToIp = (n: number) =>
  [(n >>> 24) & 255, (n >>> 16) & 255, (n >>> 8) & 255, n & 255].join(".");

function enumerateIps(start: string, end: string): string[] | { error: string } {
  const s = ipToInt(start);
  const e = ipToInt(end);
  if (s === null || e === null) return { error: "invalid" };
  if (e < s) return { error: "reversed" };
  if (e - s + 1 > 65536) return { error: "toobig" };
  const out: string[] = [];
  for (let n = s; n <= e; n++) out.push(intToIp(n));
  return out;
}

/** Parse a ports field: "22, 80, 8000-8010" → sorted unique list. Empty ⇒
 * [] (the server then uses its common-ports default). */
function parsePorts(text: string): number[] {
  const set = new Set<number>();
  for (const tok of text.split(/[\s,]+/).filter(Boolean)) {
    const range = tok.match(/^(\d+)-(\d+)$/);
    if (range) {
      const a = Number(range[1]);
      const b = Number(range[2]);
      for (let p = a; p <= b && p - a < 2000; p++) if (p >= 1 && p <= 65535) set.add(p);
    } else {
      const p = Number(tok);
      if (Number.isInteger(p) && p >= 1 && p <= 65535) set.add(p);
    }
  }
  return [...set].sort((a, b) => a - b);
}

const STATUS_TONE: Record<Status, Tone> = {
  pending: "neutral",
  dead: "neutral",
  up: "warning",
  open: "success",
};

/** Best-guess URL to open a host in the browser: https only when a secure
 *  web port is open and a plain one isn't, else http. */
function openUrl(row: Row): string {
  const p = row.openPorts;
  const secureOnly = (p.includes(443) || p.includes(8443)) && !(p.includes(80) || p.includes(8080));
  return `${secureOnly ? "https" : "http"}://${row.ip}`;
}

function downloadBlob(name: string, content: string, mime: string) {
  const url = URL.createObjectURL(new Blob([content], { type: mime }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  URL.revokeObjectURL(url);
}

const csvCell = (v: string | number) => {
  const s = String(v ?? "");
  return /[",\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
};

export default function IpScanTool() {
  const { t } = useTranslation();
  const toast = useToast();
  const [start, setStart] = useState("");
  const [end, setEnd] = useState("");
  const [portsText, setPortsText] = useState("");
  const [showPorts, setShowPorts] = useState(false);
  const [aliveOnly, setAliveOnly] = useState(false);
  const [rows, setRows] = useState<Map<string, Row>>(new Map());
  const [scanning, setScanning] = useState(false);
  const [total, setTotal] = useState(0);
  const [portCount, setPortCount] = useState(0);
  const abortRef = useRef<AbortController | null>(null);

  const interfaces = useQuery({
    queryKey: ["netscan-interfaces"],
    queryFn: async () => unwrap(await api.GET("/netscan/interfaces")),
    staleTime: 60_000,
  });

  // Default the range to the detected primary subnet once.
  const seeded = useRef(false);
  useEffect(() => {
    if (seeded.current || !interfaces.data || interfaces.data.length === 0) return;
    const primary = interfaces.data.find((i) => i.primary) ?? interfaces.data[0];
    setStart(primary.start);
    setEnd(primary.end);
    seeded.current = true;
  }, [interfaces.data]);

  const resetToSubnet = () => {
    const primary = interfaces.data?.find((i) => i.primary) ?? interfaces.data?.[0];
    if (primary) {
      setStart(primary.start);
      setEnd(primary.end);
    }
  };

  const stop = () => {
    abortRef.current?.abort();
    abortRef.current = null;
    setScanning(false);
  };

  const scan = async () => {
    const ips = enumerateIps(start, end);
    if ("error" in ips) {
      toast(
        "error",
        ips.error === "reversed"
          ? t("tools.utility.ipscan.errorReversed")
          : ips.error === "toobig"
            ? t("tools.utility.ipscan.errorTooBig")
            : t("tools.utility.ipscan.errorInvalid"),
      );
      return;
    }
    // Pre-seed every address as a grey pending row (the Angry-IP feel).
    const init = new Map<string, Row>();
    for (const ip of ips) init.set(ip, { ip, status: "pending", openPorts: [] });
    setRows(init);
    setTotal(ips.length);

    const ports = parsePorts(portsText);
    const controller = new AbortController();
    abortRef.current = controller;
    setScanning(true);

    try {
      const res = await fetch("/api/netscan", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        credentials: "same-origin",
        body: JSON.stringify({ start, end, ports }),
        signal: controller.signal,
      });
      if (!res.ok || !res.body) {
        toast("error", t("tools.utility.ipscan.errorStart"));
        setScanning(false);
        return;
      }
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buf = "";
      // Batch DOM updates so 254 quick messages don't thrash React.
      let pending: Row[] = [];
      let raf = 0;
      const flush = () => {
        raf = 0;
        if (pending.length === 0) return;
        const batch = pending;
        pending = [];
        setRows((prev) => {
          const next = new Map(prev);
          for (const r of batch) next.set(r.ip, r);
          return next;
        });
      };
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        buf += decoder.decode(value, { stream: true });
        const lines = buf.split("\n");
        buf = lines.pop() ?? "";
        for (const line of lines) {
          if (!line.trim()) continue;
          let msg: Record<string, unknown>;
          try {
            msg = JSON.parse(line);
          } catch {
            continue;
          }
          if (msg.type === "meta") {
            setPortCount(Number(msg.ports) || 0);
          } else if (msg.type === "host") {
            const openPorts = (msg.openPorts as number[]) ?? [];
            const alive = Boolean(msg.alive);
            pending.push({
              ip: String(msg.ip),
              status: alive ? (openPorts.length > 0 ? "open" : "up") : "dead",
              hostname: (msg.hostname as string) || undefined,
              mac: (msg.mac as string) || undefined,
              vendor: (msg.vendor as string) || undefined,
              rttMs: typeof msg.rttMs === "number" && msg.rttMs > 0 ? msg.rttMs : undefined,
              openPorts,
            });
            if (!raf) raf = requestAnimationFrame(flush);
          }
        }
      }
      flush();
    } catch (err) {
      if (!(err instanceof DOMException && err.name === "AbortError")) {
        toast("error", t("tools.utility.ipscan.errorInterrupted"));
      }
    } finally {
      abortRef.current = null;
      setScanning(false);
    }
  };

  // Stop on unmount.
  useEffect(() => () => abortRef.current?.abort(), []);

  const allRows = useMemo(
    () =>
      [...rows.values()].sort((a, b) => (ipToInt(a.ip)! - ipToInt(b.ip)!)),
    [rows],
  );
  const shown = aliveOnly ? allRows.filter((r) => r.status === "up" || r.status === "open") : allRows;
  const scanned = allRows.filter((r) => r.status !== "pending").length;
  const aliveCount = allRows.filter((r) => r.status === "up" || r.status === "open").length;
  const progress = total > 0 ? Math.round((scanned / total) * 100) : 0;

  const copyAlive = async () => {
    const list = allRows
      .filter((r) => r.status === "up" || r.status === "open")
      .map((r) => r.ip)
      .join("\n");
    if (list && (await copyText(list))) toast("success", t("tools.utility.ipscan.copiedAddresses", { count: aliveCount }));
  };

  const aliveRows = () => allRows.filter((r) => r.status === "up" || r.status === "open");

  const exportTxt = () => {
    const rows = aliveRows();
    if (rows.length === 0) return;
    downloadBlob("alive-ips.txt", rows.map((r) => r.ip).join("\n") + "\n", "text/plain;charset=utf-8");
    toast("success", t("tools.utility.ipscan.exportedAddresses", { count: rows.length }));
  };

  const exportCsv = () => {
    const rows = aliveRows();
    if (rows.length === 0) return;
    const header = ["IP", "Hostname", "MAC", "Vendor", "RTT (ms)", "Open Ports"];
    const lines = [header.join(",")];
    for (const r of rows) {
      lines.push(
        [
          r.ip,
          r.hostname ?? "",
          r.mac ?? "",
          r.vendor ?? "",
          r.rttMs !== undefined ? (r.rttMs < 10 ? r.rttMs.toFixed(1) : Math.round(r.rttMs)) : "",
          r.openPorts.join(" "),
        ]
          .map(csvCell)
          .join(","),
      );
    }
    downloadBlob("ip-scan.csv", lines.join("\n") + "\n", "text/csv;charset=utf-8");
    toast("success", t("tools.utility.ipscan.exportedHosts", { count: rows.length }));
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4">
      <ToolCard title={t("tools.utility.ipscan.range")} className="shrink-0">
        <div className="flex flex-wrap items-end gap-3">
          <Field label={t("tools.utility.ipscan.from")} className="min-w-40 flex-1">
            {(p) => <Input {...p} value={start} onChange={(e) => setStart(e.target.value)} placeholder="192.168.1.1" className="font-mono" />}
          </Field>
          <Field label={t("tools.utility.ipscan.to")} className="min-w-40 flex-1">
            {(p) => <Input {...p} value={end} onChange={(e) => setEnd(e.target.value)} placeholder="192.168.1.254" className="font-mono" />}
          </Field>
          <Button
            variant="ghost"
            size="icon"
            onClick={resetToSubnet}
            title={t("tools.utility.ipscan.resetRange")}
            aria-label={t("tools.utility.ipscan.resetRange")}
            disabled={!interfaces.data?.length}
          >
            <RotateCcw className="size-4" />
          </Button>
          {scanning ? (
            <Button variant="danger" onClick={stop}>
              <Square className="size-4" />
              {t("tools.utility.ipscan.stop")}
            </Button>
          ) : (
            <Button variant="primary" onClick={scan}>
              <Play className="size-4" />
              {t("tools.utility.ipscan.scan")}
            </Button>
          )}
        </div>

        <button
          type="button"
          onClick={() => setShowPorts((v) => !v)}
          className="text-fg-muted hover:text-fg mt-3 flex cursor-pointer items-center gap-1 text-xs"
        >
          <ChevronDown className={cn("size-4 transition-transform", showPorts && "rotate-180")} />
          {portsText.trim() ? t("tools.utility.ipscan.ports") : t("tools.utility.ipscan.portsCommon")}
        </button>
        {showPorts && (
          <div className="mt-2">
            <Input
              value={portsText}
              onChange={(e) => setPortsText(e.target.value)}
              placeholder={t("tools.utility.ipscan.portsPlaceholder")}
              className="font-mono"
            />
          </div>
        )}

        {total > 0 && (
          <div className="mt-3 space-y-1">
            <div className="bg-bg-subtle h-1.5 overflow-hidden rounded-sm">
              <div
                className={cn("h-full rounded-sm transition-all", scanning ? "bg-accent" : "bg-success")}
                style={{ width: `${progress}%` }}
              />
            </div>
            <div className="text-fg-muted flex items-center justify-between gap-2 text-xs tabular-nums">
              <span>{t("tools.utility.ipscan.progress", { scanned, total, alive: aliveCount, ports: portCount })}</span>
              {scanning && <span>{t("tools.utility.ipscan.scanning")}</span>}
            </div>
          </div>
        )}
      </ToolCard>

      {total > 0 && (
        <ToolCard
          title={t("tools.utility.ipscan.hosts")}
          className="flex min-h-0 flex-1 flex-col overflow-hidden"
          right={
            <div className="flex items-center gap-2">
              <Button
                size="sm"
                variant={aliveOnly ? "secondary" : "ghost"}
                aria-pressed={aliveOnly}
                onClick={() => setAliveOnly((v) => !v)}
              >
                {t("tools.utility.ipscan.aliveOnly")}
              </Button>
              <Dropdown>
                <DropdownTrigger asChild>
                  <Button size="sm" variant="ghost" disabled={aliveCount === 0}>
                    <Download className="size-4" />
                    {t("tools.utility.ipscan.export")}
                    <ChevronDown className="size-4" />
                  </Button>
                </DropdownTrigger>
                <DropdownContent align="end">
                  <DropdownItem onSelect={copyAlive}>
                    <Copy className="size-4" />
                    {t("tools.utility.ipscan.copyAlive")}
                  </DropdownItem>
                  <DropdownItem onSelect={exportTxt}>
                    <FileText className="size-4" />
                    {t("tools.utility.ipscan.downloadTxt")}
                  </DropdownItem>
                  <DropdownItem onSelect={exportCsv}>
                    <Download className="size-4" />
                    {t("tools.utility.ipscan.downloadCsv")}
                  </DropdownItem>
                </DropdownContent>
              </Dropdown>
            </div>
          }
        >
          {/* A bare table, not the Table primitive: its own scroller would stop the
              header sticking to this one. */}
          <div className="border-edge -mx-4 -mb-4 min-h-0 flex-1 overflow-auto border-t">
            <table className="w-full min-w-[720px] border-collapse text-sm tabular-nums">
              <THead className="bg-surface sticky top-0 z-10">
                <TR>
                  <TH className="w-6 pr-0" />
                  <TH className="w-44">{t("tools.utility.ipscan.address")}</TH>
                  <TH>{t("tools.utility.ipscan.hostname")}</TH>
                  <TH>MAC</TH>
                  <TH>{t("tools.utility.ipscan.openPorts")}</TH>
                  <TH className="w-16 text-right">RTT</TH>
                </TR>
              </THead>
              <TBody>
                {shown.map((r) => (
                  <HostRow
                    key={r.ip}
                    row={r}
                    onCopy={async () => {
                      if (await copyText(r.ip)) toast("success", t("tools.utility.ipscan.copiedIp", { ip: r.ip }));
                    }}
                  />
                ))}
                {shown.length === 0 && (
                  <TR>
                    <TD colSpan={6} className="text-fg-muted py-6 text-center">
                      {t("tools.utility.ipscan.noAlive")}
                    </TD>
                  </TR>
                )}
              </TBody>
            </table>
          </div>
        </ToolCard>
      )}
    </div>
  );
}

function HostRow({ row, onCopy }: { row: Row; onCopy: () => void }) {
  const { t } = useTranslation();
  const dim = row.status === "dead" || row.status === "pending";
  return (
    <TR className={cn("group hover:bg-surface-hover", dim && "opacity-55")}>
      <TD className="pr-0">
        <StatusDot tone={STATUS_TONE[row.status]} />
      </TD>
      <TD>
        <div className="flex items-center gap-1">
          <span className="text-fg font-mono text-xs">{row.ip}</span>
          <button
            type="button"
            onClick={onCopy}
            className="text-fg-subtle hover:text-fg cursor-pointer opacity-0 transition-opacity group-hover:opacity-100"
            title={t("tools.utility.ipscan.copyIp")}
          >
            <Copy className="size-4" />
          </button>
          {(row.status === "up" || row.status === "open") && (
            <a
              href={openUrl(row)}
              target="_blank"
              rel="noreferrer"
              onClick={(e) => e.stopPropagation()}
              className="text-fg-subtle hover:text-accent opacity-0 transition-opacity group-hover:opacity-100"
              title={t("tools.utility.ipscan.openInBrowser")}
            >
              <ExternalLink className="size-4" />
            </a>
          )}
        </div>
      </TD>
      <TD className="text-fg max-w-48 truncate">
        {row.hostname || (row.status === "pending" ? "" : <span className="text-fg-subtle">—</span>)}
      </TD>
      <TD className="max-w-56 truncate text-xs">
        {row.mac ? (
          <>
            <span className="text-fg-muted font-mono">{row.mac}</span>
            {row.vendor && <span className="text-fg-subtle ml-2">{row.vendor}</span>}
          </>
        ) : (
          row.status !== "pending" && <span className="text-fg-subtle">—</span>
        )}
      </TD>
      <TD className="text-fg-muted font-mono text-xs">{row.openPorts.join(", ")}</TD>
      <TD className="text-fg-muted text-right text-xs whitespace-nowrap">
        {row.rttMs !== undefined ? `${row.rttMs < 10 ? row.rttMs.toFixed(1) : Math.round(row.rttMs)} ms` : ""}
      </TD>
    </TR>
  );
}

import { useEffect, useMemo, useState } from "react";
import QRCode from "qrcode";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { CalendarClock, Contact, FileCode2, Image as ImageIcon, Link2, Wifi, type LucideIcon } from "lucide-react";
import { cn } from "@/lib/utils";
import { Button } from "@/ui/button";
import { Field } from "@/ui/field";
import { Input, Textarea } from "@/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { Switch } from "@/ui/switch";
import { useToast } from "@/ui/toast";
import { CopyIconButton, SEGMENTS, ToolCard, segment } from "../kit";

/**
 * QR code generator. Four payload builders (plain text/URL, Wi-Fi join,
 * vCard 3.0 contact, iCalendar VEVENT) feed a live SVG preview and SVG/PNG
 * exports via the `qrcode` library. Everything is client-side and updates
 * as you type; oversized payloads surface an inline error instead of crashing.
 */

type Kind = "text" | "wifi" | "vcard" | "event";
type Ecl = "L" | "M" | "Q" | "H";
type WifiAuth = "WPA" | "WEP" | "nopass";

const TYPES: { id: Kind; icon: LucideIcon }[] = [
  { id: "text", icon: Link2 },
  { id: "wifi", icon: Wifi },
  { id: "vcard", icon: Contact },
  { id: "event", icon: CalendarClock },
];

const BASE_NAME: Record<Kind, string> = {
  text: "qrcode",
  wifi: "wifi-qr",
  vcard: "contact-qr",
  event: "event-qr",
};

// Wi-Fi / MECARD escaping: backslash-escape the reserved delimiters.
const wifiEsc = (s: string) => s.replace(/([\\;,:"])/g, "\\$1");

// vCard 3.0 / iCalendar text escaping: backslash first, then delimiters and newlines.
const icsEsc = (s: string) =>
  s
    .replace(/\\/g, "\\\\")
    .replace(/;/g, "\\;")
    .replace(/,/g, "\\,")
    .replace(/\r?\n/g, "\\n");

const pad = (n: number) => String(n).padStart(2, "0");

/** Format a Date as an iCalendar UTC stamp: yyyymmddThhmmssZ. */
const fmtICS = (d: Date) =>
  `${d.getUTCFullYear()}${pad(d.getUTCMonth() + 1)}${pad(d.getUTCDate())}T${pad(d.getUTCHours())}${pad(
    d.getUTCMinutes(),
  )}${pad(d.getUTCSeconds())}Z`;

/** Parse a <input type="datetime-local"> value (local time) into a UTC iCal stamp. */
const localToICS = (local: string) => {
  if (!local) return "";
  const d = new Date(local);
  return Number.isNaN(d.getTime()) ? "" : fmtICS(d);
};

/** Random hex (crypto.randomUUID is unavailable on insecure LAN origins). */
function randHex(bytes = 8) {
  const a = new Uint8Array(bytes);
  crypto.getRandomValues(a);
  return Array.from(a, (b) => b.toString(16).padStart(2, "0")).join("");
}

function friendlyError(t: TFunction, e: unknown): string {
  const msg = e instanceof Error ? e.message : String(e);
  if (/too big/i.test(msg)) return t("tools.utility.qr.errorTooBig");
  if (/no input/i.test(msg)) return t("tools.utility.qr.nothingToEncode");
  return msg || t("tools.utility.qr.errorGeneric");
}

export default function Tool() {
  const { t } = useTranslation();
  const toast = useToast();

  const [kind, setKind] = useState<Kind>("text");
  const [ecl, setEcl] = useState<Ecl>("M");

  // Text / URL
  const [text, setText] = useState("");

  // Wi-Fi
  const [wSsid, setWSsid] = useState("");
  const [wPass, setWPass] = useState("");
  const [wAuth, setWAuth] = useState<WifiAuth>("WPA");
  const [wHidden, setWHidden] = useState(false);

  // vCard
  const [vFirst, setVFirst] = useState("");
  const [vLast, setVLast] = useState("");
  const [vOrg, setVOrg] = useState("");
  const [vTitle, setVTitle] = useState("");
  const [vPhone, setVPhone] = useState("");
  const [vEmail, setVEmail] = useState("");
  const [vUrl, setVUrl] = useState("");

  // Calendar event
  const [evSummary, setEvSummary] = useState("");
  const [evLocation, setEvLocation] = useState("");
  const [evDesc, setEvDesc] = useState("");
  const [evStart, setEvStart] = useState("");
  const [evEnd, setEvEnd] = useState("");

  // Stable identifiers for the VEVENT, generated once per mount.
  const uid = useMemo(() => `${randHex(8)}@homehub`, []);
  const stamp = useMemo(() => fmtICS(new Date()), []);

  const payload = useMemo(() => {
    if (kind === "text") return text;

    if (kind === "wifi") {
      if (!wSsid.trim()) return "";
      const p = wAuth === "nopass" ? "" : wifiEsc(wPass);
      return `WIFI:T:${wAuth};S:${wifiEsc(wSsid)};P:${p};${wHidden ? "H:true;" : ""};`;
    }

    if (kind === "vcard") {
      const fn = `${vFirst} ${vLast}`.trim().replace(/\s+/g, " ");
      const any = fn || vOrg.trim() || vTitle.trim() || vPhone.trim() || vEmail.trim() || vUrl.trim();
      if (!any) return "";
      const lines = [
        "BEGIN:VCARD",
        "VERSION:3.0",
        `N:${icsEsc(vLast.trim())};${icsEsc(vFirst.trim())};;;`,
        `FN:${icsEsc(fn || vOrg.trim())}`,
      ];
      if (vOrg.trim()) lines.push(`ORG:${icsEsc(vOrg.trim())}`);
      if (vTitle.trim()) lines.push(`TITLE:${icsEsc(vTitle.trim())}`);
      if (vPhone.trim()) lines.push(`TEL;TYPE=CELL:${icsEsc(vPhone.trim())}`);
      if (vEmail.trim()) lines.push(`EMAIL;TYPE=INTERNET:${icsEsc(vEmail.trim())}`);
      if (vUrl.trim()) lines.push(`URL:${icsEsc(vUrl.trim())}`);
      lines.push("END:VCARD");
      return lines.join("\r\n");
    }

    // Calendar event
    const start = localToICS(evStart);
    let end = localToICS(evEnd);
    // Default to a one-hour block when only the start is given.
    if (start && !evEnd) {
      const d = new Date(evStart);
      if (!Number.isNaN(d.getTime())) end = fmtICS(new Date(d.getTime() + 3_600_000));
    }
    if (!start) return "";
    const lines = [
      "BEGIN:VCALENDAR",
      "VERSION:2.0",
      "PRODID:-//HomeHub//Utilities//EN",
      "BEGIN:VEVENT",
      `UID:${uid}`,
      `DTSTAMP:${stamp}`,
    ];
    if (evSummary.trim()) lines.push(`SUMMARY:${icsEsc(evSummary.trim())}`);
    if (start) lines.push(`DTSTART:${start}`);
    if (end && (!start || end > start)) lines.push(`DTEND:${end}`);
    if (evLocation.trim()) lines.push(`LOCATION:${icsEsc(evLocation.trim())}`);
    if (evDesc.trim()) lines.push(`DESCRIPTION:${icsEsc(evDesc.trim())}`);
    lines.push("END:VEVENT", "END:VCALENDAR");
    return lines.join("\r\n");
  }, [
    kind, text, wSsid, wPass, wAuth, wHidden,
    vFirst, vLast, vOrg, vTitle, vPhone, vEmail, vUrl,
    evSummary, evLocation, evDesc, evStart, evEnd, uid, stamp,
  ]);

  const [svg, setSvg] = useState("");
  const [pngUrl, setPngUrl] = useState("");
  const [meta, setMeta] = useState<{ version: number; size: number } | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!payload) {
      setSvg("");
      setPngUrl("");
      setMeta(null);
      setError(null);
      return;
    }
    let alive = true;
    (async () => {
      try {
        const info = QRCode.create(payload, { errorCorrectionLevel: ecl });
        const [s, u] = await Promise.all([
          QRCode.toString(payload, { type: "svg", errorCorrectionLevel: ecl, margin: 2 }),
          QRCode.toDataURL(payload, { errorCorrectionLevel: ecl, margin: 2, width: 1024 }),
        ]);
        if (!alive) return;
        setSvg(s);
        setPngUrl(u);
        setMeta({ version: info.version, size: info.modules.size });
        setError(null);
      } catch (e) {
        if (!alive) return;
        setSvg("");
        setPngUrl("");
        setMeta(null);
        setError(friendlyError(t, e));
      }
    })();
    return () => {
      alive = false;
    };
  }, [payload, ecl, t]);

  const triggerDownload = (href: string, name: string) => {
    const a = document.createElement("a");
    a.href = href;
    a.download = name;
    document.body.appendChild(a);
    a.click();
    a.remove();
    toast("success", t("tools.utility.qr.saved", { name }));
  };

  const downloadSvg = () => {
    if (!svg) return;
    const url = URL.createObjectURL(new Blob([svg], { type: "image/svg+xml;charset=utf-8" }));
    triggerDownload(url, `${BASE_NAME[kind]}.svg`);
    URL.revokeObjectURL(url);
  };

  const downloadPng = () => {
    if (!pngUrl) return;
    triggerDownload(pngUrl, `${BASE_NAME[kind]}.png`);
  };

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
      {/* ---- Inputs ---- */}
      <div className="space-y-4">
        <ToolCard title={t("tools.utility.qr.content")}>
          <div className="space-y-4">
            <div className={cn(SEGMENTS, "flex w-full flex-wrap")}>
              {TYPES.map((tp) => {
                const Icon = tp.icon;
                const active = kind === tp.id;
                return (
                  <button
                    key={tp.id}
                    type="button"
                    onClick={() => setKind(tp.id)}
                    aria-pressed={active}
                    className={cn(segment(active), "flex-1 justify-center whitespace-nowrap")}
                  >
                    <Icon className="size-4 shrink-0" />
                    {t(`tools.utility.qr.types.${tp.id}`)}
                  </button>
                );
              })}
            </div>

            {kind === "text" && (
              <Field label={t("tools.utility.qr.textLabel")}>
                {(p) => (
                  <Textarea
                    {...p}
                    value={text}
                    onChange={(e) => setText(e.target.value)}
                    rows={5}
                    spellCheck={false}
                    placeholder="https://example.com"
                    className="font-mono"
                  />
                )}
              </Field>
            )}

            {kind === "wifi" && (
              <div className="space-y-3">
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field label={t("tools.utility.qr.ssid")}>
                    {(p) => (
                      <Input {...p} value={wSsid} onChange={(e) => setWSsid(e.target.value)} placeholder="MyNetwork" />
                    )}
                  </Field>
                  <Field label={t("tools.utility.qr.security")}>
                    {(p) => (
                      <Select value={wAuth} onValueChange={(v) => setWAuth(v as WifiAuth)}>
                        <SelectTrigger {...p}>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="WPA">WPA / WPA2 / WPA3</SelectItem>
                          <SelectItem value="WEP">WEP</SelectItem>
                          <SelectItem value="nopass">{t("tools.utility.qr.securityNone")}</SelectItem>
                        </SelectContent>
                      </Select>
                    )}
                  </Field>
                </div>
                {wAuth !== "nopass" && (
                  <Field label={t("tools.utility.qr.password")}>
                    {(p) => (
                      <Input {...p} value={wPass} onChange={(e) => setWPass(e.target.value)} placeholder="••••••••" />
                    )}
                  </Field>
                )}
                <div className="flex items-center justify-between gap-3">
                  <div className="min-w-0">
                    <p className="text-fg text-sm font-medium">{t("tools.utility.qr.hiddenNetwork")}</p>
                    <p className="text-fg-muted text-xs">{t("tools.utility.qr.hiddenNetworkHint")}</p>
                  </div>
                  <Switch checked={wHidden} onCheckedChange={setWHidden} />
                </div>
              </div>
            )}

            {kind === "vcard" && (
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field label={t("tools.utility.qr.firstName")}>
                  {(p) => <Input {...p} value={vFirst} onChange={(e) => setVFirst(e.target.value)} placeholder="Ada" />}
                </Field>
                <Field label={t("tools.utility.qr.lastName")}>
                  {(p) => (
                    <Input {...p} value={vLast} onChange={(e) => setVLast(e.target.value)} placeholder="Lovelace" />
                  )}
                </Field>
                <Field label={t("tools.utility.qr.organization")}>
                  {(p) => (
                    <Input {...p} value={vOrg} onChange={(e) => setVOrg(e.target.value)} placeholder="Analytical Engines" />
                  )}
                </Field>
                <Field label={t("tools.utility.qr.jobTitle")}>
                  {(p) => (
                    <Input {...p} value={vTitle} onChange={(e) => setVTitle(e.target.value)} placeholder={t("tools.utility.qr.jobTitlePlaceholder")} />
                  )}
                </Field>
                <Field label={t("tools.utility.qr.phone")}>
                  {(p) => (
                    <Input
                      {...p}
                      type="tel"
                      value={vPhone}
                      onChange={(e) => setVPhone(e.target.value)}
                      placeholder="+1 555 010 1842"
                    />
                  )}
                </Field>
                <Field label={t("tools.utility.qr.email")}>
                  {(p) => (
                    <Input
                      {...p}
                      type="email"
                      value={vEmail}
                      onChange={(e) => setVEmail(e.target.value)}
                      placeholder="ada@example.com"
                    />
                  )}
                </Field>
                <Field label={t("tools.utility.qr.website")} className="sm:col-span-2">
                  {(p) => (
                    <Input {...p} value={vUrl} onChange={(e) => setVUrl(e.target.value)} placeholder="https://example.com" />
                  )}
                </Field>
              </div>
            )}

            {kind === "event" && (
              <div className="space-y-3">
                <Field label={t("tools.utility.qr.eventTitle")}>
                  {(p) => (
                    <Input
                      {...p}
                      value={evSummary}
                      onChange={(e) => setEvSummary(e.target.value)}
                      placeholder={t("tools.utility.qr.eventTitlePlaceholder")}
                    />
                  )}
                </Field>
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field label={t("tools.utility.qr.starts")}>
                    {(p) => (
                      <Input {...p} type="datetime-local" value={evStart} onChange={(e) => setEvStart(e.target.value)} />
                    )}
                  </Field>
                  <Field label={t("tools.utility.qr.ends")} hint={t("tools.utility.qr.endsHint")}>
                    {(p) => (
                      <Input {...p} type="datetime-local" value={evEnd} onChange={(e) => setEvEnd(e.target.value)} />
                    )}
                  </Field>
                </div>
                <Field label={t("tools.utility.qr.location")}>
                  {(p) => (
                    <Input
                      {...p}
                      value={evLocation}
                      onChange={(e) => setEvLocation(e.target.value)}
                      placeholder={t("tools.utility.qr.locationPlaceholder")}
                    />
                  )}
                </Field>
                <Field label={t("tools.utility.qr.description")}>
                  {(p) => (
                    <Textarea
                      {...p}
                      value={evDesc}
                      onChange={(e) => setEvDesc(e.target.value)}
                      rows={3}
                      placeholder={t("tools.utility.qr.descriptionPlaceholder")}
                    />
                  )}
                </Field>
                <p className="text-fg-muted text-xs">{t("tools.utility.qr.eventHint")}</p>
              </div>
            )}
          </div>
        </ToolCard>

        <ToolCard title={t("tools.utility.qr.options")}>
          <Field label={t("tools.utility.qr.errorCorrection")} hint={t("tools.utility.qr.errorCorrectionHint")}>
            {(p) => (
              <Select value={ecl} onValueChange={(v) => setEcl(v as Ecl)}>
                <SelectTrigger {...p}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="L">{t("tools.utility.qr.eclLow")}</SelectItem>
                  <SelectItem value="M">{t("tools.utility.qr.eclMedium")}</SelectItem>
                  <SelectItem value="Q">{t("tools.utility.qr.eclQuartile")}</SelectItem>
                  <SelectItem value="H">{t("tools.utility.qr.eclHigh")}</SelectItem>
                </SelectContent>
              </Select>
            )}
          </Field>
        </ToolCard>
      </div>

      {/* ---- Output ---- */}
      <div className="space-y-4">
        <ToolCard
          title={t("tools.utility.qr.preview")}
          right={
            meta ? (
              <span className="text-fg-muted font-mono text-xs">
                v{meta.version} · {meta.size}×{meta.size} · EC {ecl}
              </span>
            ) : undefined
          }
        >
          <div className="space-y-3">
            {/* White in both themes: a scanner needs dark modules on a light ground. */}
            <div
              className={cn(
                "border-edge mx-auto flex aspect-square w-full max-w-[280px] items-center justify-center overflow-hidden rounded-lg border p-4",
                svg ? "bg-white" : "bg-bg-subtle",
              )}
            >
              {svg ? (
                <div
                  className="h-full w-full [&_svg]:block [&_svg]:h-full [&_svg]:w-full"
                  dangerouslySetInnerHTML={{ __html: svg }}
                />
              ) : (
                <span className="text-fg-subtle text-xs">
                  {error ? t("tools.utility.qr.previewError") : t("tools.utility.qr.previewEmpty")}
                </span>
              )}
            </div>

            {error && (
              <div className="bg-danger-soft text-danger-soft-fg rounded-md px-3 py-2 text-sm">{error}</div>
            )}

            <div className="flex gap-2">
              <Button variant="secondary" size="sm" className="flex-1" onClick={downloadSvg} disabled={!svg}>
                <FileCode2 className="size-4" />
                {t("tools.utility.qr.downloadSvg")}
              </Button>
              <Button variant="secondary" size="sm" className="flex-1" onClick={downloadPng} disabled={!pngUrl}>
                <ImageIcon className="size-4" />
                {t("tools.utility.qr.downloadPng")}
              </Button>
            </div>
          </div>
        </ToolCard>

        <ToolCard
          title={t("tools.utility.qr.encoded")}
          right={payload ? <CopyIconButton value={payload} label={t("tools.utility.qr.copyEncoded")} /> : undefined}
        >
          <Textarea
            readOnly
            value={payload}
            rows={6}
            spellCheck={false}
            placeholder={t("tools.utility.qr.encodedPlaceholder")}
            className="resize-none font-mono"
          />
          <p className="text-fg-muted mt-2 text-xs">
            {payload ? t("tools.utility.qr.charCount", { count: payload.length }) : t("tools.utility.qr.nothingToEncode")}
          </p>
        </ToolCard>
      </div>
    </div>
  );
}

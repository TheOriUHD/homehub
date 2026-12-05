import { useMemo, useRef, useState, type ReactNode } from "react";
import type { TFunction } from "i18next";
import {
  ArrowLeftRight,
  Binary,
  CircleAlert,
  FileDigit,
  FlaskConical,
  Image as ImageIcon,
  Link2,
  ListTree,
  Lock,
  LockOpen,
  ScanSearch,
  Trash2,
  TriangleAlert,
  Type,
  Upload,
  X,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import { formatBytes } from "@/lib/file-lang";
import { cn } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Input } from "@/ui/input";
import { Switch } from "@/ui/switch";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { CopyIconButton, ResultRow, SEGMENTS, ToolCard, segment } from "../kit";

/**
 * Base64 & URL encode / decode — two self-contained sections, everything live
 * and entirely in the browser.
 *
 * Base64 is UTF-8 safe both ways: encode runs the string through TextEncoder
 * and chunks the bytes into `btoa` (so multi-byte characters and emoji survive),
 * decode reverses it through TextDecoder. Decoding is lenient — it accepts the
 * URL-safe alphabet, missing padding and stray whitespace — and when the bytes
 * aren't valid UTF-8 it falls back to a lossy preview instead of crashing. A
 * file → data-URL panel covers binary payloads.
 *
 * The URL section wraps encodeURIComponent / encodeURI both ways with friendly
 * errors on malformed escapes, plus a `new URL()` parser that breaks any URL
 * into its parts and lists every query parameter.
 */

// ---------------------------------------------------------------------------
// Base64 helpers
// ---------------------------------------------------------------------------

const CHUNK = 0x8000; // 32 KiB — safely under the String.fromCharCode arg limit

/** UTF-8 string → Base64 (standard, or URL-safe with `-_` and stripped padding). */
function encodeBase64(text: string, urlSafe: boolean): string {
  const bytes = new TextEncoder().encode(text);
  let bin = "";
  for (let i = 0; i < bytes.length; i += CHUNK) {
    bin += String.fromCharCode(...bytes.subarray(i, i + CHUNK));
  }
  let b64 = btoa(bin);
  if (urlSafe) b64 = b64.replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  return b64;
}

type Decoded = { text: string; lossy: boolean };

/** Base64 (standard or URL-safe, padded or not) → UTF-8 string. Throws on garbage. */
function decodeBase64(input: string, t: TFunction): Decoded {
  let s = input.replace(/\s+/g, "").replace(/-/g, "+").replace(/_/g, "/");
  if (s.length === 0) return { text: "", lossy: false };
  if (!/^[A-Za-z0-9+/]*={0,2}$/.test(s)) {
    throw new Error(t("tools.utility.base64.errAlphabet"));
  }
  const rem = s.length % 4;
  if (rem === 1) throw new Error(t("tools.utility.base64.errLength"));
  if (rem) s += "=".repeat(4 - rem);
  let bin: string;
  try {
    bin = atob(s);
  } catch {
    throw new Error(t("tools.utility.base64.errDecode"));
  }
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  try {
    return { text: new TextDecoder("utf-8", { fatal: true }).decode(bytes), lossy: false };
  } catch {
    // Valid Base64, but the bytes aren't UTF-8 text (likely binary) — show a lossy view.
    return { text: new TextDecoder("utf-8").decode(bytes), lossy: true };
  }
}

type Conv = { output: string; error: string | null; warning: string | null };

function base64Convert(input: string, dir: Dir, urlSafe: boolean, t: TFunction): Conv {
  if (!input) return { output: "", error: null, warning: null };
  try {
    if (dir === "encode") return { output: encodeBase64(input, urlSafe), error: null, warning: null };
    const { text, lossy } = decodeBase64(input, t);
    return {
      output: text,
      error: null,
      warning: lossy ? t("tools.utility.base64.warnLossy") : null,
    };
  } catch (e) {
    return { output: "", error: e instanceof Error ? e.message : t("tools.utility.base64.errInput"), warning: null };
  }
}

// ---------------------------------------------------------------------------
// URL helpers
// ---------------------------------------------------------------------------

function urlConvert(input: string, dir: Dir, full: boolean, t: TFunction): Conv {
  if (!input) return { output: "", error: null, warning: null };
  try {
    const output = dir === "encode"
      ? (full ? encodeURI(input) : encodeURIComponent(input))
      : (full ? decodeURI(input) : decodeURIComponent(input));
    return { output, error: null, warning: null };
  } catch {
    return {
      output: "",
      error: dir === "decode" ? t("tools.utility.base64.errPercent") : t("tools.utility.base64.errEncode"),
      warning: null,
    };
  }
}

const DEFAULT_PORTS: Record<string, string> = {
  "http:": "80",
  "https:": "443",
  "ws:": "80",
  "wss:": "443",
  "ftp:": "21",
};

type Parsed =
  | null
  | { ok: false; error: string }
  | { ok: true; url: URL; assumed: boolean; params: [string, string][] };

/** Parse with `new URL`; if it looks scheme-less, retry assuming https:// so hosts still parse. */
function parseUrl(input: string, t: TFunction): Parsed {
  const raw = input.trim();
  if (!raw) return null;
  let url: URL | null = null;
  let assumed = false;
  // Only treat the input as already-schemed when it carries a real scheme, so a
  // bare "host:port" (nas:5000, homehub.local:8443) isn't misread as an opaque
  // scheme by WHATWG. That means either "scheme://…" (http/https/ftp/ws…) or an
  // authority-less scheme like mailto:/tel: whose colon is NOT followed by a port
  // digit. Everything else assumes https:// so the host still parses.
  if (/^[a-z][a-z0-9+.-]*:(\/\/|(?!\d))/i.test(raw)) {
    try {
      url = new URL(raw);
    } catch {
      /* invalid */
    }
  } else {
    try {
      url = new URL(`https://${raw}`);
      assumed = true;
    } catch {
      try {
        url = new URL(raw);
      } catch {
        /* fall through to error */
      }
    }
  }
  if (!url) {
    return { ok: false, error: t("tools.utility.base64.errUrl") };
  }
  const params: [string, string][] = [];
  url.searchParams.forEach((v, k) => params.push([k, v]));
  return { ok: true, url, assumed, params };
}

// ---------------------------------------------------------------------------
// Shared bits
// ---------------------------------------------------------------------------

type Dir = "encode" | "decode";
type Section = "base64" | "url";

const PANE =
  "border-edge bg-bg-subtle w-full rounded-md border p-2.5 font-mono text-xs text-fg " +
  "min-h-[190px] resize-y leading-relaxed transition-colors " +
  "focus:border-accent focus:outline-none focus:ring-1 focus:ring-accent";

const byteLen = (s: string) => (s ? new TextEncoder().encode(s).length : 0);

function Segmented<T extends string>({
  value,
  onChange,
  options,
}: {
  value: T;
  onChange: (v: T) => void;
  options: { value: T; label: ReactNode }[];
}) {
  return (
    <div className={SEGMENTS}>
      {options.map((o) => (
        <button key={o.value} type="button" aria-pressed={value === o.value} onClick={() => onChange(o.value)} className={segment(value === o.value)}>
          {o.label}
        </button>
      ))}
    </div>
  );
}

/** The encode / decode choice, the same in both panels. */
function DirToggle({ value, onChange }: { value: Dir; onChange: (v: Dir) => void }) {
  const { t } = useTranslation();
  return (
    <Segmented<Dir>
      value={value}
      onChange={onChange}
      options={[
        { value: "encode", label: (<><Lock className="size-4" />{t("tools.utility.base64.encode")}</>) },
        { value: "decode", label: (<><LockOpen className="size-4" />{t("tools.utility.base64.decode")}</>) },
      ]}
    />
  );
}

function ErrorBox({ children }: { children: ReactNode }) {
  return (
    <div className="bg-danger-soft text-danger-soft-fg mt-3 flex items-start gap-2 rounded-lg p-2.5 text-sm">
      <CircleAlert className="mt-0.5 size-4 shrink-0" />
      <span>{children}</span>
    </div>
  );
}

function WarnBox({ children }: { children: ReactNode }) {
  return (
    <div className="bg-warning-soft text-warning-soft-fg mt-3 flex items-start gap-2 rounded-lg p-2.5 text-xs">
      <TriangleAlert className="size-4 shrink-0" />
      <span>{children}</span>
    </div>
  );
}

/** A labelled read-only monospace output block with its own copy button. */
function OutputBlock({ label, value, minH = "min-h-[104px]" }: { label: string; value: string; minH?: string }) {
  const { t } = useTranslation();
  return (
    <div>
      <div className="mb-1 flex items-center gap-2">
        <span className="text-fg text-sm font-medium">{label}</span>
        <span className="text-fg-subtle text-xs tabular-nums">{t("tools.utility.base64.chars", { n: value.length.toLocaleString() })}</span>
        <span className="flex-1" />
        <CopyIconButton value={value} label={t("tools.utility.base64.copyLabel", { label })} />
      </div>
      <textarea readOnly value={value} spellCheck={false} className={cn(PANE, minH, "cursor-text")} />
    </div>
  );
}

/** Small ghost button, shared by the "Load sample" / "Clear" rows. */
function MiniActions({ onSample, onClear, clearDisabled }: { onSample: () => void; onClear: () => void; clearDisabled: boolean }) {
  const { t } = useTranslation();
  return (
    <div className="mt-2 flex flex-wrap items-center gap-1.5">
      <Button size="sm" variant="ghost" onClick={onSample}>
        <FlaskConical className="size-4" />
        {t("tools.utility.base64.loadSample")}
      </Button>
      <Button size="sm" variant="ghost" onClick={onClear} disabled={clearDisabled}>
        <Trash2 className="size-4" />
        {t("tools.utility.base64.clearInput")}
      </Button>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Base64 · text
// ---------------------------------------------------------------------------

function Base64TextPanel() {
  const { t } = useTranslation();
  const [input, setInput] = useState("");
  const [dir, setDir] = useState<Dir>("encode");
  const [urlSafe, setUrlSafe] = useState(false);

  const result = useMemo(() => base64Convert(input, dir, urlSafe, t), [input, dir, urlSafe, t]);
  const inBytes = useMemo(() => byteLen(input), [input]);
  const outBytes = useMemo(() => byteLen(result.output), [result.output]);

  const swap = () => {
    if (!result.output || result.error) return;
    setInput(result.output);
    setDir((d) => (d === "encode" ? "decode" : "encode"));
  };

  const loadSample = () =>
    setInput(
      dir === "encode"
        ? "HomeHub 🏠 — encode me to Base64! Grüße, 日本語, and emoji 🎉 all survive."
        : "SGVsbG8sIHdvcmxkISDwn4yN",
    );

  const inLabel = dir === "encode" ? t("tools.utility.base64.plainText") : "Base64";
  const outLabel = dir === "encode" ? "Base64" : t("tools.utility.base64.plainText");

  return (
    <div className="space-y-4">
      <ToolCard>
        <div className="flex flex-wrap items-center gap-x-5 gap-y-3">
          <DirToggle value={dir} onChange={setDir} />
          <label className="text-fg-muted flex cursor-pointer items-center gap-2 text-xs select-none">
            <Switch checked={urlSafe} onCheckedChange={setUrlSafe} />
            {t("tools.utility.base64.urlSafe")}
            <span className="text-fg-subtle hidden sm:inline">{t("tools.utility.base64.urlSafeHint")}</span>
          </label>
          <span className="flex-1" />
          <span className="text-fg-subtle text-xs tabular-nums">
            {t("tools.utility.base64.sizeIn", { chars: input.length.toLocaleString(), bytes: inBytes.toLocaleString() })}
          </span>
        </div>
      </ToolCard>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        {/* Input */}
        <ToolCard title={inLabel}>
          <textarea
            value={input}
            onChange={(e) => setInput(e.target.value)}
            placeholder={dir === "encode" ? t("tools.utility.base64.placeholderEncode") : t("tools.utility.base64.placeholderDecode")}
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            data-gramm="false"
            className={cn(PANE, result.error && "border-danger/60 focus:border-danger")}
          />
          <MiniActions onSample={loadSample} onClear={() => setInput("")} clearDisabled={!input} />
          {result.error && <ErrorBox>{result.error}</ErrorBox>}
        </ToolCard>

        {/* Output */}
        <ToolCard
          title={outLabel}
          right={
            <div className="flex items-center gap-1.5">
              {urlSafe && dir === "encode" && <Badge>{t("tools.utility.base64.urlSafeBadge")}</Badge>}
              <Button
                size="sm"
                variant="ghost"
                onClick={swap}
                disabled={!result.output || !!result.error}
                title={t("tools.utility.base64.swapHint")}
              >
                <ArrowLeftRight className="size-4" />
                {t("tools.utility.base64.swap")}
              </Button>
              <CopyIconButton value={result.output} label={t("tools.utility.base64.copyLabel", { label: outLabel })} />
            </div>
          }
        >
          <textarea
            readOnly
            value={result.output}
            placeholder={result.error ? t("tools.utility.base64.outputError") : t("tools.utility.base64.outputEmpty")}
            spellCheck={false}
            className={cn(PANE, "cursor-text")}
          />
          <div className="text-fg-subtle mt-2 min-h-[1.25rem] text-xs tabular-nums">
            {result.output ? t("tools.utility.base64.sizeOut", { chars: result.output.length.toLocaleString(), bytes: outBytes.toLocaleString() }) : ""}
          </div>
          {result.warning && <WarnBox>{result.warning}</WarnBox>}
        </ToolCard>
      </div>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Base64 · file → data URL
// ---------------------------------------------------------------------------

const MAX_FILE = 15 * 1024 * 1024;

type FileMeta = { name: string; size: number; type: string };

function Base64FilePanel() {
  const { t } = useTranslation();
  const [meta, setMeta] = useState<FileMeta | null>(null);
  const [dataUrl, setDataUrl] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  const read = (f: File) => {
    setError(null);
    setDataUrl("");
    setMeta({ name: f.name, size: f.size, type: f.type });
    if (f.size > MAX_FILE) {
      setError(t("tools.utility.base64.errFileSize", { size: formatBytes(f.size), max: formatBytes(MAX_FILE) }));
      return;
    }
    setBusy(true);
    const reader = new FileReader();
    reader.onload = () => {
      setDataUrl(typeof reader.result === "string" ? reader.result : "");
      setBusy(false);
    };
    reader.onerror = () => {
      setError(t("tools.utility.base64.errFileRead"));
      setBusy(false);
    };
    reader.readAsDataURL(f);
  };

  const clear = () => {
    setMeta(null);
    setDataUrl("");
    setError(null);
    setBusy(false);
    if (inputRef.current) inputRef.current.value = "";
  };

  const bare = dataUrl ? dataUrl.slice(dataUrl.indexOf(",") + 1) : "";
  const isImage = !!meta && meta.type.startsWith("image/") && !!dataUrl;

  return (
    <ToolCard title={t("tools.utility.base64.fileTitle")}>
      <input
        ref={inputRef}
        type="file"
        className="hidden"
        onChange={(e) => {
          const f = e.target.files?.[0];
          if (f) read(f);
        }}
      />

      {!meta ? (
        <button
          type="button"
          onClick={() => inputRef.current?.click()}
          onDragOver={(e) => {
            e.preventDefault();
            setDragOver(true);
          }}
          onDragLeave={() => setDragOver(false)}
          onDrop={(e) => {
            e.preventDefault();
            setDragOver(false);
            const f = e.dataTransfer.files?.[0];
            if (f) read(f);
          }}
          className={cn(
            "flex w-full cursor-pointer flex-col items-center justify-center gap-2 rounded-lg border border-dashed px-4 py-8 text-center transition-colors",
            dragOver ? "border-accent bg-accent-soft" : "border-edge hover:border-edge-strong",
          )}
        >
          <Upload className="text-fg-muted size-4" />
          <span className="text-fg text-sm font-medium">{t("tools.utility.base64.dropTitle")}</span>
          <span className="text-fg-subtle text-xs">{t("tools.utility.base64.dropHint", { max: formatBytes(MAX_FILE) })}</span>
        </button>
      ) : (
        <div className="space-y-3">
          <div className="border-edge flex items-start gap-3 rounded-lg border p-3">
            <div className="min-w-0 flex-1">
              <ResultRow label={t("tools.utility.base64.fileName")} value={meta.name} mono={false} />
              <ResultRow label={t("tools.utility.base64.fileType")} value={meta.type || t("tools.utility.base64.unknown")} mono={false} />
              <ResultRow label={t("tools.utility.base64.fileSize")} value={`${formatBytes(meta.size)} · ${t("tools.utility.base64.bytes", { n: meta.size.toLocaleString() })}`} mono={false} />
              {bare && <ResultRow label={t("tools.utility.base64.base64Length")} value={t("tools.utility.base64.chars", { n: bare.length.toLocaleString() })} mono={false} />}
            </div>
            <div className="flex shrink-0 items-center gap-1">
              <Button size="sm" variant="ghost" onClick={() => inputRef.current?.click()}>
                {t("tools.utility.base64.replaceFile")}
              </Button>
              <Button size="sm" variant="ghost" className="w-7.5 px-0" onClick={clear} aria-label={t("tools.utility.base64.removeFile")} title={t("tools.utility.base64.removeFile")}>
                <X className="size-4" />
              </Button>
            </div>
          </div>

          {error && <ErrorBox>{error}</ErrorBox>}
          {busy && <p className="text-fg-muted text-xs">{t("tools.utility.base64.readingFile")}</p>}

          {isImage && (
            <div className="border-edge flex flex-col items-center gap-2 rounded-lg border p-3">
              <span className="text-fg-muted flex items-center gap-1.5 self-start text-xs font-medium">
                <ImageIcon className="size-4" />
                {t("tools.utility.base64.preview")}
              </span>
              <img src={dataUrl} alt={t("tools.utility.base64.previewAlt")} className="max-h-56 max-w-full rounded-md object-contain" />
            </div>
          )}

          {dataUrl && (
            <>
              <OutputBlock label={t("tools.utility.base64.dataUrl")} value={dataUrl} minH="min-h-[120px]" />
              <OutputBlock label={t("tools.utility.base64.base64Only")} value={bare} minH="min-h-[120px]" />
            </>
          )}
        </div>
      )}
    </ToolCard>
  );
}

// ---------------------------------------------------------------------------
// URL · encode / decode
// ---------------------------------------------------------------------------

type UrlMode = "component" | "full";

function UrlConvertPanel() {
  const { t } = useTranslation();
  const [input, setInput] = useState("");
  const [dir, setDir] = useState<Dir>("encode");
  const [mode, setMode] = useState<UrlMode>("component");

  const result = useMemo(() => urlConvert(input, dir, mode === "full", t), [input, dir, mode, t]);

  const swap = () => {
    if (!result.output || result.error) return;
    setInput(result.output);
    setDir((d) => (d === "encode" ? "decode" : "encode"));
  };

  const loadSample = () =>
    setInput(
      dir === "encode"
        ? "name=John Doe & city=São Paulo/日本?ok"
        : "name%3DJohn%20Doe%20%26%20city%3DS%C3%A3o%20Paulo",
    );

  return (
    <ToolCard title={t("tools.utility.base64.urlTitle")}>
      <div className="mb-3 flex flex-wrap items-center gap-x-5 gap-y-3">
        <DirToggle value={dir} onChange={setDir} />
        <Segmented<UrlMode>
          value={mode}
          onChange={setMode}
          options={[
            { value: "component", label: t("tools.utility.base64.component") },
            { value: "full", label: t("tools.utility.base64.fullUrl") },
          ]}
        />
        <span className="text-fg-subtle hidden text-xs sm:block">{mode === "component" ? t("tools.utility.base64.componentHint") : t("tools.utility.base64.fullUrlHint")}</span>
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <div>
          <div className="mb-1 flex items-center gap-2">
            <span className="text-fg text-sm font-medium">{dir === "encode" ? t("tools.utility.base64.plainText") : t("tools.utility.base64.encoded")}</span>
            <span className="text-fg-subtle text-xs tabular-nums">{t("tools.utility.base64.chars", { n: input.length.toLocaleString() })}</span>
          </div>
          <textarea
            value={input}
            onChange={(e) => setInput(e.target.value)}
            placeholder={dir === "encode" ? t("tools.utility.base64.placeholderUrlEncode") : t("tools.utility.base64.placeholderUrlDecode")}
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            data-gramm="false"
            className={cn(PANE, "min-h-[150px]", result.error && "border-danger/60 focus:border-danger")}
          />
          <MiniActions onSample={loadSample} onClear={() => setInput("")} clearDisabled={!input} />
          {result.error && <ErrorBox>{result.error}</ErrorBox>}
        </div>

        <div>
          <div className="mb-1 flex items-center gap-2">
            <span className="text-fg text-sm font-medium">{dir === "encode" ? t("tools.utility.base64.encoded") : t("tools.utility.base64.plainText")}</span>
            <span className="text-fg-subtle text-xs tabular-nums">{t("tools.utility.base64.chars", { n: result.output.length.toLocaleString() })}</span>
            <span className="flex-1" />
            <Button
              size="sm"
              variant="ghost"
              onClick={swap}
              disabled={!result.output || !!result.error}
              title={t("tools.utility.base64.swapHint")}
            >
              <ArrowLeftRight className="size-4" />
              {t("tools.utility.base64.swap")}
            </Button>
            <CopyIconButton value={result.output} label={t("tools.utility.base64.copyOutput")} />
          </div>
          <textarea
            readOnly
            value={result.output}
            placeholder={result.error ? t("tools.utility.base64.outputError") : t("tools.utility.base64.outputEmpty")}
            spellCheck={false}
            className={cn(PANE, "min-h-[150px] cursor-text")}
          />
        </div>
      </div>
    </ToolCard>
  );
}

// ---------------------------------------------------------------------------
// URL · parse
// ---------------------------------------------------------------------------

const PARSE_SAMPLE = "https://user:pass@example.com:8443/path/to/page?q=hello+world&lang=en&tags=a&tags=b#section";

function UrlParsePanel() {
  const { t } = useTranslation();
  const [input, setInput] = useState("");
  const parsed = useMemo(() => parseUrl(input, t), [input, t]);

  const rows: { label: string; value: string }[] = [];
  if (parsed && parsed.ok) {
    const u = parsed.url;
    const port = u.port || (DEFAULT_PORTS[u.protocol] ? t("tools.utility.base64.portDefault", { port: DEFAULT_PORTS[u.protocol] }) : "—");
    rows.push({ label: t("tools.utility.base64.part.protocol"), value: u.protocol });
    if (u.username) rows.push({ label: t("tools.utility.base64.part.username"), value: u.username });
    if (u.password) rows.push({ label: t("tools.utility.base64.part.password"), value: u.password });
    rows.push({ label: t("tools.utility.base64.part.host"), value: u.host });
    rows.push({ label: t("tools.utility.base64.part.hostname"), value: u.hostname });
    rows.push({ label: t("tools.utility.base64.part.port"), value: port });
    rows.push({ label: t("tools.utility.base64.part.path"), value: u.pathname || "—" });
    rows.push({ label: t("tools.utility.base64.part.queryString"), value: u.search || "—" });
    rows.push({ label: t("tools.utility.base64.part.fragment"), value: u.hash || "—" });
    rows.push({ label: t("tools.utility.base64.part.origin"), value: u.origin });
  }

  return (
    <ToolCard
      title={t("tools.utility.base64.parseTitle")}
      right={
        parsed && parsed.ok ? (
          <span className="text-fg-muted text-xs tabular-nums">{t("tools.utility.base64.params", { count: parsed.params.length })}</span>
        ) : undefined
      }
    >
      <div className="relative">
        <Input
          value={input}
          onChange={(e) => setInput(e.target.value)}
          placeholder="https://example.com:8443/path?q=1&lang=en#top"
          spellCheck={false}
          autoCapitalize="off"
          autoCorrect="off"
          className="pr-9 font-mono text-xs"
        />
        {input && (
          <button
            type="button"
            onClick={() => setInput("")}
            aria-label={t("tools.utility.base64.clearInput")}
            className="text-fg-subtle hover:text-fg absolute inset-y-0 right-0 flex w-9 cursor-pointer items-center justify-center"
          >
            <X className="size-4" />
          </button>
        )}
      </div>
      <div className="mt-2">
        <Button size="sm" variant="ghost" onClick={() => setInput(PARSE_SAMPLE)}>
          <FlaskConical className="size-4" />
          {t("tools.utility.base64.loadSample")}
        </Button>
      </div>

      {!parsed ? (
        <p className="text-fg-muted mt-3 flex items-center gap-2 text-sm">
          <ScanSearch className="size-4" />
          {t("tools.utility.base64.parseEmpty")}
        </p>
      ) : !parsed.ok ? (
        <ErrorBox>{parsed.error}</ErrorBox>
      ) : (
        <div className="mt-3 space-y-3">
          {parsed.assumed && (
            <WarnBox>
              {t("tools.utility.base64.assumedScheme")}
            </WarnBox>
          )}

          <div className="border-edge divide-edge divide-y rounded-lg border px-3">
            {rows.map((r) => (
              <ResultRow key={r.label} label={r.label} value={r.value} mono />
            ))}
          </div>

          <div>
            <div className="text-fg mb-1 flex items-center gap-1.5 text-sm font-medium">
              <ListTree className="size-4" />
              {t("tools.utility.base64.queryParams")}
            </div>
            {parsed.params.length === 0 ? (
              <p className="text-fg-muted text-sm">{t("tools.utility.base64.noParams")}</p>
            ) : (
              <div className="border-edge overflow-hidden rounded-lg border">
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("tools.utility.base64.key")}</TH>
                      <TH>{t("tools.utility.base64.valueDecoded")}</TH>
                      <TH className="w-9" />
                    </TR>
                  </THead>
                  <TBody>
                    {parsed.params.map(([k, v], i) => (
                      <TR key={`${k}-${i}`}>
                        <TD className="text-fg font-mono text-xs break-all">{k}</TD>
                        <TD className="text-fg font-mono text-xs break-all">
                          {v || <span className="text-fg-subtle">{t("tools.utility.base64.empty")}</span>}
                        </TD>
                        <TD className="px-1">
                          <CopyIconButton value={v} label={t("tools.utility.base64.copyParam", { key: k })} />
                        </TD>
                      </TR>
                    ))}
                  </TBody>
                </Table>
              </div>
            )}
          </div>
        </div>
      )}
    </ToolCard>
  );
}

// ---------------------------------------------------------------------------
// Root
// ---------------------------------------------------------------------------

export default function Tool() {
  const { t } = useTranslation();
  const [section, setSection] = useState<Section>("base64");
  const [b64tab, setB64tab] = useState<"text" | "file">("text");

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <Segmented<Section>
          value={section}
          onChange={setSection}
          options={[
            { value: "base64", label: (<><Binary className="size-4" />Base64</>) },
            { value: "url", label: (<><Link2 className="size-4" />URL</>) },
          ]}
        />
        <span className="text-fg-subtle text-xs">
          {section === "base64" ? t("tools.utility.base64.sectionBase64Hint") : t("tools.utility.base64.sectionUrlHint")}
        </span>
      </div>

      {/* Base64 section — panels stay mounted so switching tabs keeps your work. */}
      <div className={cn("space-y-4", section !== "base64" && "hidden")}>
        <Segmented
          value={b64tab}
          onChange={setB64tab}
          options={[
            { value: "text", label: (<><Type className="size-4" />{t("tools.utility.base64.tabText")}</>) },
            { value: "file", label: (<><FileDigit className="size-4" />{t("tools.utility.base64.tabFile")}</>) },
          ]}
        />
        <div className={cn(b64tab !== "text" && "hidden")}>
          <Base64TextPanel />
        </div>
        <div className={cn(b64tab !== "file" && "hidden")}>
          <Base64FilePanel />
        </div>
      </div>

      {/* URL section */}
      <div className={cn("space-y-4", section !== "url" && "hidden")}>
        <UrlConvertPanel />
        <UrlParsePanel />
      </div>
    </div>
  );
}

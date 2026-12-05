import { useMemo, useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
  AlertTriangle,
  ArrowDownUp,
  Braces,
  CornerDownLeft,
  ListTree,
  Plus,
  Send,
  Terminal,
  Timer,
  WrapText,
  X,
} from "lucide-react";
import { api, isApiError, unwrap, type ApiSchemas } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Input, Textarea } from "@/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { EmptyState } from "@/ui/states";
import { Table, TBody, TD, TR } from "@/ui/table";
import { useToast } from "@/ui/toast";
import { CopyIconButton, SEGMENTS, ToolCard, segment } from "../kit";

/**
 * HTTP request tester — a mini API client (Postman-lite). Builds a request from
 * a method + URL + repeatable header rows + optional body, POSTs it to
 * /tools/http (the server performs the fetch), and lays the reply out: a
 * status header coloured by class, a Body panel that pretty-prints JSON when it
 * can, and a Headers panel. Every output is copyable; the request is also
 * exportable as a cURL command. Request failures ("no such host", "too many
 * redirects") surface inline and via a toast.
 */

type HTTPResult = ApiSchemas["HTTPResult"];

type ReqBody = {
  method: string;
  url: string;
  headers?: Record<string, string>;
  body?: string;
};

const METHODS = ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"] as const;
const BODY_METHODS = new Set(["POST", "PUT", "PATCH", "DELETE"]);

/** Common header names offered as autocomplete in the key field. */
const HEADER_NAMES = [
  "Accept",
  "Accept-Encoding",
  "Authorization",
  "Cache-Control",
  "Content-Type",
  "Cookie",
  "Origin",
  "Referer",
  "User-Agent",
  "X-Api-Key",
  "X-Requested-With",
];

type Example = { method: string; url: string; label: string };
const EXAMPLES: Example[] = [
  { method: "GET", url: "https://api.github.com/zen", label: "github.com/zen" },
  { method: "GET", url: "https://httpbin.org/json", label: "httpbin/json" },
  { method: "GET", url: "https://httpbin.org/headers", label: "httpbin/headers" },
  { method: "POST", url: "https://httpbin.org/post", label: "httpbin/post" },
];

type HeaderRow = { id: number; key: string; value: string };

// ---- helpers --------------------------------------------------------------

/** Prepend https:// when the user typed a bare host. */
function normalizeUrl(raw: string): string {
  const t = raw.trim();
  if (!t) return t;
  return /^[a-z][a-z0-9+.-]*:\/\//i.test(t) ? t : `https://${t}`;
}

function headersObject(rows: HeaderRow[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const r of rows) {
    const k = r.key.trim();
    if (k) out[k] = r.value;
  }
  return out;
}

/** Case-insensitive header lookup over the response header map. */
function lookupHeader(headers: Record<string, string>, name: string): string | undefined {
  const target = name.toLowerCase();
  for (const [k, v] of Object.entries(headers)) if (k.toLowerCase() === target) return v;
  return undefined;
}

function humanSize(n: number): string {
  if (n < 1024) return `${n} B`;
  const kib = n / 1024;
  if (kib < 1024) return `${kib.toFixed(kib < 10 ? 2 : 1)} KiB`;
  const mib = kib / 1024;
  if (mib < 1024) return `${mib.toFixed(mib < 10 ? 2 : 1)} MiB`;
  return `${(mib / 1024).toFixed(2)} GiB`;
}

function humanDuration(ms: number): string {
  if (ms < 1000) return `${Math.round(ms)} ms`;
  return `${(ms / 1000).toFixed(2)} s`;
}

/** POSIX single-quote a shell argument for the cURL export. */
function shellQuote(s: string): string {
  return `'${s.replace(/'/g, `'\\''`)}'`;
}

function toCurl(method: string, url: string, headers: Record<string, string>, body: string | undefined): string {
  const parts = [`curl`];
  if (method !== "GET") parts.push(`-X ${method}`);
  parts.push(shellQuote(url));
  for (const [k, v] of Object.entries(headers)) parts.push(`-H ${shellQuote(`${k}: ${v}`)}`);
  if (body != null && body !== "") parts.push(`--data-raw ${shellQuote(body)}`);
  return parts.join(" \\\n  ");
}

/** Colour + badge tone for a status code, by class. */
function statusStyle(status: number): { tone: Parameters<typeof Badge>[0]["tone"]; cls: string } {
  if (status >= 200 && status < 300) return { tone: "success", cls: "text-success" };
  if (status >= 300 && status < 400) return { tone: "warning", cls: "text-warning" };
  if (status >= 400) return { tone: "danger", cls: "text-danger" };
  return { tone: "neutral", cls: "text-fg-muted" };
}

// ---- component ------------------------------------------------------------

let ROW_SEQ = 1;

export default function Tool() {
  const { t } = useTranslation();
  const toast = useToast();
  const [method, setMethod] = useState<string>("GET");
  const [url, setUrl] = useState("https://api.github.com/zen");
  const [rows, setRows] = useState<HeaderRow[]>([{ id: ROW_SEQ++, key: "", value: "" }]);
  const [body, setBody] = useState("");
  const [attempted, setAttempted] = useState(false);
  const [sentUrl, setSentUrl] = useState("");
  const runId = useRef(0);
  const [runKey, setRunKey] = useState(0);

  const bodyAllowed = BODY_METHODS.has(method);

  const mutation = useMutation<HTTPResult, unknown, ReqBody>({
    mutationFn: async (payload) => unwrap(await api.POST("/tools/http", { body: payload })),
    onSuccess: () => {
      runId.current += 1;
      setRunKey(runId.current);
    },
    onError: (e) => toast("error", isApiError(e) ? e.message : String(e)),
  });

  const urlError = attempted && !url.trim() ? t("tools.utility.http.urlRequired") : null;

  const buildPayload = (over?: Partial<ReqBody>): ReqBody => {
    const finalUrl = normalizeUrl(over?.url ?? url);
    const hdrs = over?.headers ?? headersObject(rows);
    const useMethod = over?.method ?? method;
    const payload: ReqBody = { method: useMethod, url: finalUrl };
    if (Object.keys(hdrs).length) payload.headers = hdrs;
    const b = over?.body ?? body;
    if (BODY_METHODS.has(useMethod) && b.trim() !== "") payload.body = b;
    return payload;
  };

  const submit = () => {
    setAttempted(true);
    if (!url.trim()) return;
    const payload = buildPayload();
    setSentUrl(payload.url);
    mutation.mutate(payload);
  };

  const runExample = (ex: Example) => {
    setMethod(ex.method);
    setUrl(ex.url);
    const nextBody = ex.method === "POST" ? `{\n  "hello": "world"\n}` : "";
    setBody(nextBody);
    const hdrs: Record<string, string> = ex.method === "POST" ? { "Content-Type": "application/json" } : {};
    setRows(
      ex.method === "POST"
        ? [{ id: ROW_SEQ++, key: "Content-Type", value: "application/json" }]
        : [{ id: ROW_SEQ++, key: "", value: "" }],
    );
    setAttempted(true);
    const payload = buildPayload({ method: ex.method, url: ex.url, headers: hdrs, body: nextBody });
    setSentUrl(payload.url);
    mutation.mutate(payload);
  };

  // --- header row editing ---
  const setRow = (id: number, patch: Partial<HeaderRow>) =>
    setRows((prev) => prev.map((r) => (r.id === id ? { ...r, ...patch } : r)));
  const addRow = () => setRows((prev) => [...prev, { id: ROW_SEQ++, key: "", value: "" }]);
  const removeRow = (id: number) =>
    setRows((prev) => {
      const next = prev.filter((r) => r.id !== id);
      return next.length ? next : [{ id: ROW_SEQ++, key: "", value: "" }];
    });

  const activeHeaders = rows.filter((r) => r.key.trim()).length;
  const curl = toCurl(method, normalizeUrl(url) || "URL", headersObject(rows), bodyAllowed && body.trim() ? body : undefined);

  const formatBody = () => {
    try {
      setBody(JSON.stringify(JSON.parse(body), null, 2));
    } catch {
      toast("error", t("tools.utility.http.bodyNotJson"));
    }
  };

  const reqError = mutation.isError ? (isApiError(mutation.error) ? mutation.error.message : String(mutation.error)) : null;

  return (
    <div className="space-y-4">
      <ToolCard
        title={
          <span className="flex items-center gap-2">
            <Send className="text-fg-muted size-4" />
            {t("tools.utility.http.request")}
          </span>
        }
        right={
          url.trim() ? (
            <span className="text-fg-muted flex items-center gap-1 text-xs">
              <Terminal className="size-4" />
              cURL
              <CopyIconButton value={curl} label={t("tools.utility.http.copyCurl")} />
            </span>
          ) : null
        }
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          {/* method · url · send ------------------------------------------- */}
          <div className="flex flex-col gap-2 sm:flex-row sm:items-start">
            <div className="sm:w-36">
              <Select value={method} onValueChange={setMethod}>
                <SelectTrigger aria-label={t("tools.utility.http.method")}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {METHODS.map((m) => (
                    <SelectItem key={m} value={m}>
                      <span className="font-mono font-semibold">{m}</span>
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="min-w-0 flex-1">
              <Input
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                placeholder="https://api.example.com/path"
                aria-label={t("tools.utility.http.requestUrl")}
                aria-invalid={urlError ? true : undefined}
                spellCheck={false}
                autoComplete="off"
                autoCapitalize="off"
                className="font-mono"
              />
              {urlError && <p className="text-danger mt-1 text-xs">{urlError}</p>}
            </div>
            <Button type="submit" variant="primary" loading={mutation.isPending}>
              {t(mutation.isPending ? "tools.utility.http.sending" : "tools.utility.http.send")}
            </Button>
          </div>

          {/* headers editor ------------------------------------------------ */}
          <div className="mt-4">
            <div className="mb-2 flex items-center gap-2">
              <span className="text-fg-muted text-xs">{t("tools.utility.http.headers")}</span>
              {activeHeaders > 0 && <Badge>{activeHeaders}</Badge>}
              <span className="flex-1" />
              <Button type="button" size="sm" variant="ghost" onClick={addRow}>
                <Plus className="size-4" />
                {t("tools.utility.http.addHeader")}
              </Button>
            </div>
            <datalist id="http-header-names">
              {HEADER_NAMES.map((n) => (
                <option key={n} value={n} />
              ))}
            </datalist>
            <div className="space-y-2">
              {rows.map((r) => (
                <div key={r.id} className="flex items-center gap-2">
                  <Input
                    value={r.key}
                    onChange={(e) => setRow(r.id, { key: e.target.value })}
                    placeholder={t("tools.utility.http.headerName")}
                    list="http-header-names"
                    spellCheck={false}
                    autoComplete="off"
                    autoCapitalize="off"
                    className="w-2/5 min-w-0 shrink-0 font-mono sm:w-64"
                  />
                  <span className="text-fg-subtle shrink-0">:</span>
                  <Input
                    value={r.value}
                    onChange={(e) => setRow(r.id, { value: e.target.value })}
                    placeholder={t("tools.utility.http.headerValue")}
                    spellCheck={false}
                    autoComplete="off"
                    autoCapitalize="off"
                    className="min-w-0 flex-1 font-mono"
                  />
                  <Button
                    type="button"
                    size="icon"
                    variant="ghost"
                    onClick={() => removeRow(r.id)}
                    aria-label={t("tools.utility.http.removeHeader")}
                    title={t("tools.utility.http.removeHeader")}
                  >
                    <X />
                  </Button>
                </div>
              ))}
            </div>
          </div>

          {/* body ---------------------------------------------------------- */}
          {bodyAllowed && (
            <div className="mt-4">
              <div className="mb-2 flex items-center gap-2">
                <span className="text-fg-muted text-xs">{t("tools.utility.http.body")}</span>
                <span className="flex-1" />
                <Button type="button" size="sm" variant="ghost" onClick={formatBody} disabled={!body.trim()}>
                  <Braces className="size-4" />
                  {t("tools.utility.http.formatJson")}
                </Button>
              </div>
              <Textarea
                value={body}
                onChange={(e) => setBody(e.target.value)}
                placeholder={`{\n  "key": "value"\n}`}
                spellCheck={false}
                rows={7}
                className="font-mono"
              />
            </div>
          )}

          <p className="text-fg-subtle mt-3 flex items-center gap-1.5 text-xs">
            <CornerDownLeft className="size-4" />
            {t("tools.utility.http.enterHint")}
          </p>
        </form>

        <div className="mt-3 flex flex-wrap items-center gap-1.5">
          <span className="text-fg-muted mr-1 text-xs">{t("tools.utility.http.examples")}</span>
          {EXAMPLES.map((ex) => (
            <Button
              key={ex.url + ex.method}
              type="button"
              size="sm"
              variant="ghost"
              className="font-mono text-xs"
              disabled={mutation.isPending}
              onClick={() => runExample(ex)}
            >
              <span className="font-semibold">{ex.method}</span>
              {ex.label}
            </Button>
          ))}
        </div>
      </ToolCard>

      {reqError && !mutation.isPending && (
        <ToolCard>
          <div className="flex items-start gap-2.5 text-sm">
            <AlertTriangle className="text-danger mt-0.5 size-4 shrink-0" />
            <div className="min-w-0">
              <p className="text-fg font-medium">{t("tools.utility.http.requestFailed")}</p>
              <p className="text-fg-muted break-words">{reqError}</p>
            </div>
          </div>
        </ToolCard>
      )}

      {mutation.data && !mutation.isPending && !mutation.isError && (
        <ResponsePanel key={runKey} r={mutation.data} sentUrl={sentUrl} />
      )}

      {(!mutation.data || mutation.isError) && !reqError && !mutation.isPending && (
        <ToolCard>
          <EmptyState title={t("tools.utility.http.empty")} />
        </ToolCard>
      )}
    </div>
  );
}

// ---- response -------------------------------------------------------------

function ResponsePanel({ r, sentUrl }: { r: HTTPResult; sentUrl: string }) {
  const { t } = useTranslation();
  const [tab, setTab] = useState<"body" | "headers">("body");
  const [view, setView] = useState<"pretty" | "raw">("pretty");
  const [wrap, setWrap] = useState(false);

  const style = statusStyle(r.status);
  const contentType = lookupHeader(r.headers, "content-type") ?? "";
  const looksJson = !r.binary && (/\bjson\b/i.test(contentType) || /^\s*[[{]/.test(r.body));

  const pretty = useMemo(() => {
    if (!looksJson) return null;
    try {
      return JSON.stringify(JSON.parse(r.body), null, 2);
    } catch {
      return null;
    }
  }, [r.body, looksJson]);

  const redirected = sentUrl && r.finalUrl && r.finalUrl !== sentUrl;

  const displayBody = r.binary
    ? t("tools.utility.http.binaryBody")
    : view === "pretty" && pretty != null
      ? pretty
      : r.body;

  const headersText = r.headerKeys.map((k) => `${k}: ${r.headers[k] ?? ""}`).join("\n");

  return (
    <>
      {/* status header ---------------------------------------------------- */}
      <ToolCard>
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="flex min-w-0 items-baseline gap-3">
            <span className={cn("font-mono text-base font-semibold tabular-nums", style.cls)}>
              {r.status || "—"}
            </span>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <Badge tone={style.tone}>
                  {r.statusText || `${r.status}`}
                </Badge>
                <span className="text-fg-subtle font-mono text-xs">{r.proto}</span>
              </div>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
            <span className="text-fg-muted flex items-center gap-1.5">
              <Timer className="text-fg-subtle size-4" />
              <span className="font-mono tabular-nums">{humanDuration(r.durationMs)}</span>
            </span>
            <span className="text-fg-muted flex items-center gap-1.5">
              <ArrowDownUp className="text-fg-subtle size-4" />
              <span className="font-mono tabular-nums">{humanSize(r.size)}</span>
            </span>
          </div>
        </div>

        {redirected && (
          <p className="text-fg-muted border-edge mt-3 border-t pt-3 text-xs">
            <span className="text-fg-subtle">{t("tools.utility.http.redirectedTo")} </span>
            <span className="font-mono break-all">{r.finalUrl}</span>
          </p>
        )}
        {r.truncated && (
          <p className="bg-warning-soft mt-3 flex items-start gap-2 rounded-md px-3 py-2 text-sm">
            <AlertTriangle className="text-warning mt-0.5 size-4 shrink-0" />
            <span className="text-fg-muted">{t("tools.utility.http.truncated")}</span>
          </p>
        )}
      </ToolCard>

      {/* body / headers --------------------------------------------------- */}
      <ToolCard
        title={
          <div className={SEGMENTS}>
            <button type="button" aria-pressed={tab === "body"} onClick={() => setTab("body")} className={segment(tab === "body")}>
              <ListTree className="size-4" />
              {t("tools.utility.http.body")}
            </button>
            <button type="button" aria-pressed={tab === "headers"} onClick={() => setTab("headers")} className={segment(tab === "headers")}>
              <ListTree className="size-4" />
              {t("tools.utility.http.headers")}
              <span className="text-fg-subtle text-xs">{r.headerKeys.length}</span>
            </button>
          </div>
        }
        right={
          tab === "body" ? (
            <div className="flex items-center gap-1.5">
              {pretty != null && (
                <div className={SEGMENTS}>
                  {(["pretty", "raw"] as const).map((v) => (
                    <button key={v} type="button" aria-pressed={view === v} onClick={() => setView(v)} className={segment(view === v)}>
                      {t(`tools.utility.http.view.${v}`)}
                    </button>
                  ))}
                </div>
              )}
              <button
                type="button"
                onClick={() => setWrap((w) => !w)}
                aria-label={t("tools.utility.http.toggleWrap")}
                title={t("tools.utility.http.toggleWrap")}
                aria-pressed={wrap}
                className={cn(
                  "inline-flex size-7 items-center justify-center rounded-md transition-colors",
                  wrap ? "bg-accent-soft text-accent-soft-fg" : "text-fg-subtle hover:text-fg hover:bg-bg-subtle",
                )}
              >
                <WrapText className="size-4" />
              </button>
              {!r.binary && r.body !== "" && <CopyIconButton value={displayBody} label={t("tools.utility.http.copyBody")} />}
            </div>
          ) : (
            <CopyIconButton value={headersText} label={t("tools.utility.http.copyHeaders")} />
          )
        }
      >
        {tab === "body" ? (
          <BodyView displayBody={displayBody} empty={!r.binary && r.body === ""} wrap={wrap} />
        ) : (
          <HeadersView r={r} />
        )}
      </ToolCard>
    </>
  );
}

function BodyView({ displayBody, empty, wrap }: { displayBody: string; empty: boolean; wrap: boolean }) {
  const { t } = useTranslation();
  if (empty) {
    return <EmptyState title={t("tools.utility.http.emptyBody")} />;
  }
  return (
    <pre
      className={cn(
        "border-edge bg-bg-subtle text-fg max-h-[30rem] overflow-auto rounded-md border p-3 font-mono text-xs leading-relaxed",
        wrap ? "break-words whitespace-pre-wrap" : "whitespace-pre",
      )}
    >
      {displayBody}
    </pre>
  );
}

function HeadersView({ r }: { r: HTTPResult }) {
  const { t } = useTranslation();
  if (r.headerKeys.length === 0) {
    return <EmptyState title={t("tools.utility.http.noHeaders")} />;
  }
  return (
    <Table>
      <TBody>
        {r.headerKeys.map((k, i) => {
          const value = r.headers[k] ?? "";
          return (
            <TR key={`${k}-${i}`}>
              <TD className="text-fg-muted w-48 pl-0 font-mono text-xs break-words">{k}</TD>
              <TD className="text-fg font-mono text-xs break-all">{value || "—"}</TD>
              <TD className="w-8 pr-0 text-right">
                {value && <CopyIconButton value={value} label={t("tools.utility.http.copyHeader", { name: k })} />}
              </TD>
            </TR>
          );
        })}
      </TBody>
    </Table>
  );
}

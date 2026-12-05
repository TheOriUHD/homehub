import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import SparkMD5 from "spark-md5";
import jsSha1 from "js-sha1";
import { sha256 as jsSha256 } from "js-sha256";
import * as jsSha512 from "js-sha512";
import { useTranslation } from "react-i18next";
import {
  CircleCheck,
  FileText,
  FlaskConical,
  Loader2,
  ShieldAlert,
  ShieldCheck,
  ShieldX,
  Trash2,
  TriangleAlert,
  Type,
  Upload,
  X,
} from "lucide-react";
import { formatBytes } from "@/lib/file-lang";
import { cn } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Input, Textarea } from "@/ui/input";
import { SkeletonRows } from "@/ui/skeleton";
import { EmptyState } from "@/ui/states";
import { Switch } from "@/ui/switch";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { CopyIconButton, ResultRow, SEGMENTS, ToolCard, segment } from "../kit";

/**
 * Hash & checksum generator — MD5, SHA-1, SHA-256, SHA-384 and SHA-512 for
 * text (live) or any file, plus a case-insensitive verify field.
 *
 * MD5 comes from `spark-md5` (works in every context, and streamed in 4 MB
 * chunks for big files so the tab never freezes). The SHA family comes from
 * WebCrypto when available (fast), with a pure-JS fallback (js-sha1/256/512) so
 * the whole SHA family also works on a plain-http LAN origin, where
 * `crypto.subtle` is undefined.
 */

type Algo = "MD5" | "SHA-1" | "SHA-256" | "SHA-384" | "SHA-512";
type Hashes = Record<Algo, string>;

/** WebCrypto SubtleCrypto if the context allows it (HTTPS or localhost), else null. */
const SUBTLE: SubtleCrypto | null =
  typeof crypto !== "undefined" && typeof crypto.subtle?.digest === "function" ? crypto.subtle : null;

const ALGOS: { algo: Algo; bits: number; subtle: AlgorithmIdentifier | null; note: string }[] = [
  { algo: "MD5", bits: 128, subtle: null, note: "noteMd5" },
  { algo: "SHA-1", bits: 160, subtle: "SHA-1", note: "noteSha1" },
  { algo: "SHA-256", bits: 256, subtle: "SHA-256", note: "noteSha256" },
  { algo: "SHA-384", bits: 384, subtle: "SHA-384", note: "noteSha2" },
  { algo: "SHA-512", bits: 512, subtle: "SHA-512", note: "noteSha2" },
];

/** hex length → the algorithm that produces it, for auto-detecting a pasted checksum. */
const BY_HEX_LEN: Record<number, Algo> = { 32: "MD5", 40: "SHA-1", 64: "SHA-256", 96: "SHA-384", 128: "SHA-512" };

const SAMPLE = "The quick brown fox jumps over the lazy dog";

const MAX_FILE = 512 * 1024 * 1024; // read-into-memory ceiling; above this we bow out politely
const CHUNK = 4 * 1024 * 1024;

const TEXTAREA = "min-h-[150px] resize-y font-mono leading-relaxed";

/** ArrayBuffer → lowercase hex. */
function toHex(buf: ArrayBuffer): string {
  const bytes = new Uint8Array(buf);
  let out = "";
  for (let i = 0; i < bytes.length; i++) out += bytes[i].toString(16).padStart(2, "0");
  return out;
}

async function subtleHex(algo: AlgorithmIdentifier, data: BufferSource): Promise<string> {
  const digest = await SUBTLE!.digest(algo, data);
  return toHex(digest);
}

// Pure-JS SHA fallback so every algorithm works on a plain-http LAN origin
// (where crypto.subtle is undefined). WebCrypto is still preferred when
// present — it's faster on big files — but these guarantee coverage.
const JS_SHA: Record<Exclude<Algo, "MD5">, (d: string | ArrayBuffer) => string> = {
  "SHA-1": jsSha1 as unknown as (d: string | ArrayBuffer) => string,
  "SHA-256": jsSha256,
  "SHA-384": jsSha512.sha384,
  "SHA-512": jsSha512.sha512,
};

async function shaFamily(str: string | null, buf: ArrayBuffer | null): Promise<Omit<Hashes, "MD5">> {
  const data: BufferSource | string = buf ?? str ?? "";
  if (SUBTLE && buf === null) {
    const bytes = new TextEncoder().encode(str ?? "");
    const [s1, s256, s384, s512] = await Promise.all([
      subtleHex("SHA-1", bytes),
      subtleHex("SHA-256", bytes),
      subtleHex("SHA-384", bytes),
      subtleHex("SHA-512", bytes),
    ]);
    return { "SHA-1": s1, "SHA-256": s256, "SHA-384": s384, "SHA-512": s512 };
  }
  if (SUBTLE && buf !== null) {
    const [s1, s256, s384, s512] = await Promise.all([
      subtleHex("SHA-1", buf),
      subtleHex("SHA-256", buf),
      subtleHex("SHA-384", buf),
      subtleHex("SHA-512", buf),
    ]);
    return { "SHA-1": s1, "SHA-256": s256, "SHA-384": s384, "SHA-512": s512 };
  }
  const src = buf ?? (str ?? "");
  void data;
  return {
    "SHA-1": JS_SHA["SHA-1"](src),
    "SHA-256": JS_SHA["SHA-256"](src),
    "SHA-384": JS_SHA["SHA-384"](src),
    "SHA-512": JS_SHA["SHA-512"](src),
  };
}

/** Hash a UTF-8 string. MD5 + the full SHA family, everywhere. */
async function hashText(text: string): Promise<Hashes> {
  return { MD5: SparkMD5.hash(text), ...(await shaFamily(text, null)) };
}

/**
 * Hash a file's bytes. MD5 is streamed in chunks (yielding to the event loop so
 * the progress bar paints). In a secure context the SHA family is one fast
 * WebCrypto call over the whole buffer; on a plain-http origin (no crypto.subtle)
 * it is computed by incremental pure-JS hashers folded into the same chunked
 * loop, so it yields to the event loop between chunks instead of freezing the tab.
 */
async function hashBuffer(buf: ArrayBuffer, onProgress: (p: number) => void): Promise<Hashes> {
  const spark = new SparkMD5.ArrayBuffer();
  // No WebCrypto → hash the SHA family incrementally alongside MD5 so it yields
  // between chunks; in a secure context leave it to the fast WebCrypto path below.
  const sha =
    SUBTLE === null
      ? {
          "SHA-1": jsSha1.sha1.create(),
          "SHA-256": jsSha256.create(),
          "SHA-384": jsSha512.sha384.create(),
          "SHA-512": jsSha512.sha512.create(),
        }
      : null;
  const total = buf.byteLength;
  let offset = 0;
  while (offset < total) {
    const end = Math.min(offset + CHUNK, total);
    const chunk = buf.slice(offset, end);
    spark.append(chunk);
    if (sha) {
      sha["SHA-1"].update(chunk);
      sha["SHA-256"].update(chunk);
      sha["SHA-384"].update(chunk);
      sha["SHA-512"].update(chunk);
    }
    offset = end;
    onProgress(total ? (offset / total) * 0.92 : 1);
    await new Promise((r) => setTimeout(r)); // let the UI breathe between chunks
  }
  const shaHashes = sha
    ? {
        "SHA-1": sha["SHA-1"].hex(),
        "SHA-256": sha["SHA-256"].hex(),
        "SHA-384": sha["SHA-384"].hex(),
        "SHA-512": sha["SHA-512"].hex(),
      }
    : await shaFamily(null, buf);
  const out: Hashes = { MD5: spark.end(), ...shaHashes };
  onProgress(1);
  return out;
}

type FileMeta = { name: string; size: number; type: string };

type Tab = "text" | "file";

type Compare =
  | { state: "match"; algo: Algo; guessed: Algo | null }
  | { state: "mismatch"; guessed: Algo | null; token: string }
  | { state: "unavailable"; guessed: Algo }
  | { state: "invalid" }
  | { state: "nohashes" };

export default function Tool() {
  const { t } = useTranslation();
  const [tab, setTab] = useState<Tab>("text");

  // Text source (live, debounced).
  const [text, setText] = useState("");
  const [textHashes, setTextHashes] = useState<Hashes | null>(null);

  // File source.
  const [file, setFile] = useState<FileMeta | null>(null);
  const [fileHashes, setFileHashes] = useState<Hashes | null>(null);
  const [busy, setBusy] = useState(false);
  const [progress, setProgress] = useState(0);
  const [fileError, setFileError] = useState<string | null>(null);
  const [dragOver, setDragOver] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);
  const jobRef = useRef(0);

  // Verify field + display option.
  const [expected, setExpected] = useState("");
  const [uppercase, setUppercase] = useState(false);

  const byteLen = useMemo(() => new TextEncoder().encode(text).length, [text]);

  // Live text hashing — debounced, with a cancel guard so a slow older compute
  // can never overwrite a newer result. The previous digest stays on screen
  // while typing (no flicker); an empty field clears it.
  useEffect(() => {
    if (!text) {
      setTextHashes(null);
      return;
    }
    let cancelled = false;
    const id = window.setTimeout(() => {
      void hashText(text).then((h) => {
        if (!cancelled) setTextHashes(h);
      });
    }, 150);
    return () => {
      cancelled = true;
      window.clearTimeout(id);
    };
  }, [text]);

  const processFile = useCallback(async (f: File) => {
    const job = ++jobRef.current;
    setTab("file");
    setFileError(null);
    setFile({ name: f.name, size: f.size, type: f.type });
    setFileHashes(null);
    setProgress(0);
    if (f.size > MAX_FILE) {
      setFileError(t("tools.utility.hash.tooLarge", { size: formatBytes(f.size), limit: formatBytes(MAX_FILE) }));
      return;
    }
    setBusy(true);
    try {
      const buf = await f.arrayBuffer();
      if (jobRef.current !== job) return;
      const h = await hashBuffer(buf, (p) => {
        if (jobRef.current === job) setProgress(p);
      });
      if (jobRef.current !== job) return;
      setFileHashes(h);
    } catch (e) {
      if (jobRef.current === job) setFileError(e instanceof Error ? e.message : t("tools.utility.hash.readError"));
    } finally {
      if (jobRef.current === job) setBusy(false);
    }
  }, [t]);

  const clearFile = () => {
    jobRef.current++; // abandon any in-flight job
    setFile(null);
    setFileHashes(null);
    setFileError(null);
    setBusy(false);
    setProgress(0);
    if (inputRef.current) inputRef.current.value = "";
  };

  const activeHashes = tab === "text" ? textHashes : fileHashes;
  const hasInput = tab === "text" ? text.length > 0 : !!file;
  const show = (h: string) => (uppercase ? h.toUpperCase() : h);

  // ---- Verify: compare the pasted value against the active digests ----------
  const compare = useMemo<Compare | null>(() => {
    const raw = expected.trim();
    if (!raw) return null;
    // Accept a full checksum line ("<hash>  filename") and common separators.
    const token = raw.split(/\s{2,}|\s+\*/)[0].replace(/^0x/i, "").replace(/[:\s-]/g, "").toLowerCase();
    if (!token || !/^[0-9a-f]+$/.test(token)) return { state: "invalid" };
    const guessed = BY_HEX_LEN[token.length] ?? null;
    if (!activeHashes) return { state: "nohashes" };
    const hashes = activeHashes;
    const hit = ALGOS.find((a) => hashes[a.algo] && hashes[a.algo].toLowerCase() === token);
    if (hit) return { state: "match", algo: hit.algo, guessed };
    // No match: if the length points at an algo we couldn't compute (insecure
    // context → no SHA), say so rather than crying "mismatch".
    if (guessed && !hashes[guessed]) return { state: "unavailable", guessed };
    return { state: "mismatch", guessed, token };
  }, [expected, activeHashes]);

  const matchedAlgo = compare && compare.state === "match" ? compare.algo : null;

  let copyAll = "";
  if (activeHashes) {
    const h = activeHashes;
    copyAll = ALGOS.filter((a) => h[a.algo]).map((a) => `${a.algo}: ${show(h[a.algo])}`).join("\n");
  }

  return (
    <div className="space-y-4">
      {/* Source selector */}
      <div className="flex flex-wrap items-center gap-3">
        <div className={SEGMENTS}>
          {(["text", "file"] as const).map((v) => (
            <button key={v} type="button" aria-pressed={tab === v} onClick={() => setTab(v)} className={segment(tab === v)}>
              {v === "text" ? <Type className="size-4" /> : <FileText className="size-4" />}
              {t(`tools.utility.hash.tab.${v}`)}
            </button>
          ))}
        </div>
        <span className="text-fg-muted text-xs">
          {t(tab === "text" ? "tools.utility.hash.textHint" : "tools.utility.hash.fileHint")}
        </span>
      </div>

      {/* Input */}
      {tab === "text" ? (
        <ToolCard
          title={t("tools.utility.hash.textInput")}
          right={
            <span className="text-fg-subtle text-xs tabular-nums">
              {t("tools.utility.hash.charsBytes", { chars: text.length.toLocaleString(), bytes: byteLen.toLocaleString() })}
            </span>
          }
        >
          <Textarea
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder={t("tools.utility.hash.textPlaceholder")}
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            data-gramm="false"
            className={TEXTAREA}
          />
          <div className="mt-2 flex flex-wrap items-center gap-1.5">
            <Button size="sm" variant="ghost" onClick={() => setText(SAMPLE)}>
              <FlaskConical className="size-4" />
              {t("tools.utility.hash.loadSample")}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setText("")} disabled={!text}>
              <Trash2 className="size-4" />
              {t("tools.utility.hash.clearText")}
            </Button>
          </div>
        </ToolCard>
      ) : (
        <ToolCard title={t("tools.utility.hash.fileInput")}>
          <input
            ref={inputRef}
            type="file"
            className="hidden"
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (f) void processFile(f);
            }}
          />
          {!file ? (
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
                if (f) void processFile(f);
              }}
              className={cn(
                "flex w-full cursor-pointer flex-col items-center justify-center gap-1 rounded-md border border-dashed px-4 py-8 text-center transition-colors",
                dragOver ? "border-accent bg-accent-soft" : "border-edge bg-bg-subtle hover:border-edge-strong",
              )}
            >
              <Upload className="text-fg-muted size-4" />
              <span className="text-fg text-sm font-medium">{t("tools.utility.hash.dropFile")}</span>
              <span className="text-fg-subtle text-xs">{t("tools.utility.hash.fileLimit", { limit: formatBytes(MAX_FILE) })}</span>
            </button>
          ) : (
            <div className="space-y-3">
              <div className="border-edge bg-bg-subtle flex items-start gap-3 rounded-md border px-3 py-2">
                <div className="min-w-0 flex-1">
                  <ResultRow label={t("common.name")} value={file.name} />
                  <ResultRow
                    label={t("tools.utility.hash.size")}
                    value={t("tools.utility.hash.sizeValue", { size: formatBytes(file.size), bytes: file.size.toLocaleString() })}
                    mono={false}
                  />
                  <ResultRow label={t("tools.utility.hash.type")} value={file.type || t("tools.utility.hash.unknownType")} mono={false} />
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  <Button size="sm" variant="ghost" onClick={() => inputRef.current?.click()}>
                    {t("tools.utility.hash.replaceFile")}
                  </Button>
                  <Button
                    size="icon"
                    variant="ghost"
                    onClick={clearFile}
                    aria-label={t("tools.utility.hash.removeFile")}
                    title={t("tools.utility.hash.removeFile")}
                  >
                    <X />
                  </Button>
                </div>
              </div>

              {busy && (
                <div className="space-y-2">
                  <div className="text-fg-muted flex items-center gap-2 text-xs">
                    <Loader2 className="size-4 animate-spin" />
                    {t("tools.utility.hash.hashing", { percent: Math.round(progress * 100) })}
                  </div>
                  <div className="bg-bg-subtle h-1.5 w-full overflow-hidden rounded-sm">
                    <div
                      className="bg-accent h-full rounded-sm transition-[width] duration-150"
                      style={{ width: `${Math.max(3, Math.round(progress * 100))}%` }}
                    />
                  </div>
                </div>
              )}

              {fileError && (
                <div className="bg-danger-soft flex items-start gap-2 rounded-md p-2.5">
                  <TriangleAlert className="text-danger mt-0.5 size-4 shrink-0" />
                  <span className="text-danger text-sm">{fileError}</span>
                </div>
              )}
            </div>
          )}
        </ToolCard>
      )}

      {/* Results */}
      <ToolCard
        title={t("tools.utility.hash.checksums")}
        right={
          activeHashes ? (
            <div className="flex items-center gap-3">
              <label className="text-fg-muted flex cursor-pointer items-center gap-1.5 text-xs select-none">
                <Switch checked={uppercase} onCheckedChange={setUppercase} />
                {t("tools.utility.hash.uppercase")}
              </label>
              <div className="flex items-center gap-1">
                <span className="text-fg-muted text-xs">{t("tools.utility.hash.copyAll")}</span>
                <CopyIconButton value={copyAll} label={t("tools.utility.hash.copyAllLabel")} />
              </div>
            </div>
          ) : undefined
        }
      >
        {!hasInput ? (
          <EmptyState title={t(tab === "text" ? "tools.utility.hash.emptyText" : "tools.utility.hash.emptyFile")} />
        ) : tab === "file" && busy ? (
          <SkeletonRows rows={ALGOS.length} />
        ) : !activeHashes ? (
          <EmptyState title={t(fileError ? "tools.utility.hash.fileFailed" : "tools.utility.hash.computing")} />
        ) : (
          <Table>
            <THead>
              <TR>
                <TH className="pl-0">{t("tools.utility.hash.algorithm")}</TH>
                <TH>{t("tools.utility.hash.checksum")}</TH>
                <TH />
              </TR>
            </THead>
            <TBody>
            {ALGOS.map(({ algo, bits, subtle, note }) => {
              const value = activeHashes[algo];
              const unavailable = !!subtle && !SUBTLE; // a SHA row on an insecure origin
              const matched = matchedAlgo === algo;
              return (
                <TR key={algo} className={cn(matched && "bg-success-soft")}>
                  <TD className="w-36 py-1.5 pl-0 align-top whitespace-nowrap">
                    <div className="text-fg flex items-center gap-2 font-medium">
                      {algo}
                      {matched && (
                        <Badge tone="success">
                          <CircleCheck className="size-3" />
                          {t("tools.utility.hash.match")}
                        </Badge>
                      )}
                    </div>
                    <div className="text-fg-muted text-xs">{t("tools.utility.hash.bits", { bits })}</div>
                  </TD>
                  <TD className="py-1.5">
                    {value ? (
                      <div className="text-fg font-mono text-xs break-all select-all">{show(value)}</div>
                    ) : unavailable ? (
                      <div className="text-fg-muted flex items-center gap-1.5 text-xs">
                        <ShieldAlert className="text-warning size-4" />
                        {t("tools.utility.hash.secureContext")}
                      </div>
                    ) : (
                      <div className="text-fg-subtle text-xs">—</div>
                    )}
                    <div className="text-fg-subtle hidden text-xs sm:block">{t(`tools.utility.hash.${note}`)}</div>
                  </TD>
                  <TD className="w-8 py-1.5 pr-0 text-right align-top">
                    {value && <CopyIconButton value={show(value)} label={t("tools.utility.hash.copyAlgo", { algo })} />}
                  </TD>
                </TR>
              );
            })}
            </TBody>
          </Table>
        )}
      </ToolCard>

      {/* Verify */}
      <ToolCard title={t("tools.utility.hash.verify")}>
        <p className="text-fg-muted mb-2 text-xs">{t("tools.utility.hash.verifyHint")}</p>
        <div className="relative">
          <Input
            value={expected}
            onChange={(e) => setExpected(e.target.value)}
            placeholder="9e107d9d372bb6826bd81d3542a419d6"
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            aria-invalid={compare?.state === "mismatch" ? true : undefined}
            className={cn("pr-8 font-mono", compare?.state === "match" && "border-success")}
          />
          {expected && (
            <button
              type="button"
              onClick={() => setExpected("")}
              aria-label={t("tools.utility.hash.clearChecksum")}
              className="text-fg-subtle hover:text-fg absolute inset-y-0 right-0 flex w-8 cursor-pointer items-center justify-center"
            >
              <X className="size-4" />
            </button>
          )}
        </div>

        {compare && (
          <div className="mt-3">
            {compare.state === "match" ? (
              <div className="bg-success-soft flex items-start gap-2 rounded-md p-2.5">
                <ShieldCheck className="text-success mt-0.5 size-4 shrink-0" />
                <div className="min-w-0">
                  <p className="text-fg text-sm font-semibold">{t("tools.utility.hash.verified", { algo: compare.algo })}</p>
                  <p className="text-fg-muted text-xs">{t("tools.utility.hash.verifiedBody", { algo: compare.algo })}</p>
                </div>
              </div>
            ) : compare.state === "mismatch" ? (
              <div className="bg-danger-soft flex items-start gap-2 rounded-md p-2.5">
                <ShieldX className="text-danger mt-0.5 size-4 shrink-0" />
                <div className="min-w-0 flex-1">
                  <p className="text-fg text-sm font-semibold">{t("tools.utility.hash.noMatch")}</p>
                  <p className="text-fg-muted text-xs">
                    {compare.guessed
                      ? t("tools.utility.hash.noMatchGuessed", { algo: compare.guessed })
                      : t("tools.utility.hash.noMatchLength", { length: compare.token.length })}
                  </p>
                  {compare.guessed && activeHashes?.[compare.guessed] && (
                    <div className="mt-2 flex items-center gap-2">
                      <code className="text-fg bg-surface min-w-0 flex-1 rounded-md px-2 py-1 font-mono text-xs break-all">
                        {show(activeHashes[compare.guessed])}
                      </code>
                      <CopyIconButton value={show(activeHashes[compare.guessed])} label={t("tools.utility.hash.copyAlgo", { algo: compare.guessed })} />
                    </div>
                  )}
                </div>
              </div>
            ) : compare.state === "unavailable" ? (
              <div className="bg-warning-soft flex items-start gap-2 rounded-md p-2.5">
                <ShieldAlert className="text-warning mt-0.5 size-4 shrink-0" />
                <div className="min-w-0">
                  <p className="text-fg text-sm font-semibold">{t("tools.utility.hash.cannotVerify", { algo: compare.guessed })}</p>
                  <p className="text-fg-muted text-xs">{t("tools.utility.hash.cannotVerifyBody")}</p>
                </div>
              </div>
            ) : compare.state === "nohashes" ? (
              <div className="bg-warning-soft text-fg-muted flex items-center gap-2 rounded-md p-2.5 text-xs">
                <TriangleAlert className="text-warning size-4 shrink-0" />
                {t(tab === "text" ? "tools.utility.hash.needText" : "tools.utility.hash.needFile")}
              </div>
            ) : (
              <div className="bg-warning-soft text-fg-muted flex items-center gap-2 rounded-md p-2.5 text-xs">
                <TriangleAlert className="text-warning size-4 shrink-0" />
                {t("tools.utility.hash.notHex")}
              </div>
            )}
          </div>
        )}
      </ToolCard>
    </div>
  );
}

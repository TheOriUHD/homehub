import { useEffect, useMemo, useState, type ReactNode } from "react";
import YAML from "yaml";
import {
  ArrowLeftRight,
  Braces,
  CircleAlert,
  CircleCheck,
  Download,
  FileCode2,
  FlaskConical,
  Minimize2,
  Trash2,
  Wand2,
} from "lucide-react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Textarea } from "@/ui/input";
import { useToast } from "@/ui/toast";
import { CopyIconButton, SEGMENTS, ToolCard, segment } from "../kit";

/**
 * JSON ↔ YAML — format, validate and convert both ways with precise errors.
 *
 * Everything is derived live from the input via a single pure `computeResult`
 * (debounced) so the output pane, validity badge and error frame always agree.
 * Parsing is forgiving in Auto mode (tries the likely format, then the other),
 * while explicit JSON/YAML modes report that parser's error exactly — with
 * line:col dug out of the browser's JSON.parse message or YAML's `linePos`.
 */

type Fmt = "json" | "yaml";
type Source = "auto" | Fmt;
type Mode = "format" | "json" | "yaml" | "minify";

type ParseErr = { message: string; line?: number; col?: number };

type Result = {
  detected: Fmt | null;
  output: string;
  outputFormat: Fmt | null;
  error: ParseErr | null;
  note: string | null;
  valid: boolean;
};

const SAMPLE = `{
  "name": "homehub",
  "version": "1.4.0",
  "enabled": true,
  "features": ["dns", "docker", "backups"],
  "server": { "host": "0.0.0.0", "port": 8080, "tls": true },
  "limits": { "maxConnections": 100, "timeoutSeconds": 30 },
  "owner": null
}`;

/** Byte offset → 1-based line/col, counting '\n' (handles \r\n gracefully). */
function offsetToLineCol(text: string, offset: number): { line: number; col: number } {
  let line = 1;
  let col = 1;
  const n = Math.min(Math.max(offset, 0), text.length);
  for (let i = 0; i < n; i++) {
    if (text.charCodeAt(i) === 10) {
      line++;
      col = 1;
    } else {
      col++;
    }
  }
  return { line, col };
}

/** Cheap intent guess for Auto mode: object/array literal ⇒ JSON, else YAML. */
function guessFormat(text: string): Fmt {
  const c = text.trimStart()[0];
  return c === "{" || c === "[" ? "json" : "yaml";
}

/** Parse in the requested format; Auto tries the guess, then falls back. */
function parseInput(text: string, source: Source): { value: unknown; detected: Fmt } {
  if (source === "json") return { value: JSON.parse(text), detected: "json" };
  if (source === "yaml") return { value: YAML.parse(text, { merge: true, intAsBigInt: true }), detected: "yaml" };
  const guess = guessFormat(text);
  const other: Fmt = guess === "json" ? "yaml" : "json";
  try {
    return { value: guess === "json" ? JSON.parse(text) : YAML.parse(text, { merge: true, intAsBigInt: true }), detected: guess };
  } catch (primary) {
    try {
      return { value: other === "json" ? JSON.parse(text) : YAML.parse(text, { merge: true, intAsBigInt: true }), detected: other };
    } catch {
      throw primary; // surface the error for the format it most looked like
    }
  }
}

/** Turn a JSON.parse SyntaxError or a YAMLParseError into a friendly message + line:col. */
function normalizeError(err: unknown, text: string, t: TFunction): ParseErr {
  const e = err as { name?: string; message?: string; linePos?: Array<{ line: number; col: number }> };

  // YAML: it hands us line/col directly and a code-framed message.
  if (e && (e.name === "YAMLParseError" || Array.isArray(e.linePos))) {
    const pos = Array.isArray(e.linePos) ? e.linePos[0] : undefined;
    let msg = String(e.message ?? t("tools.utility.json-yaml.invalidYaml")).split("\n")[0];
    msg = msg.replace(/\s*at line \d+,?\s*column \d+:?\s*$/i, "").trim();
    return { message: msg || t("tools.utility.json-yaml.invalidYaml"), line: pos?.line, col: pos?.col };
  }

  // JSON: derive position from the message ("… at position N" or "line N column M").
  const raw = String(e?.message ?? t("tools.utility.json-yaml.invalidJson"));
  let line: number | undefined;
  let col: number | undefined;
  const lc = raw.match(/line (\d+) column (\d+)/i);
  if (lc) {
    line = Number(lc[1]);
    col = Number(lc[2]);
  } else {
    const pos = raw.match(/position (\d+)/i);
    if (pos) {
      ({ line, col } = offsetToLineCol(text, Number(pos[1])));
    } else if (/unexpected end/i.test(raw)) {
      ({ line, col } = offsetToLineCol(text, text.length));
    }
  }
  const msg = raw
    .replace(/,\s*(?:\.\.\.)?".*$/is, "")
    .replace(/\s*(?:in|after) JSON at position \d+.*$/is, "")
    .replace(/\s*in JSON$/i, "")
    .replace(/^JSON\.parse:\s*/i, "")
    .trim();
  return { message: msg || t("tools.utility.json-yaml.invalidJson"), line, col };
}

/** The single source of truth: parse + stringify per the chosen mode. Never throws. */
function computeResult(text: string, source: Source, indent: number, mode: Mode, t: TFunction): Result {
  const empty: Result = { detected: null, output: "", outputFormat: null, error: null, note: null, valid: false };
  if (!text.trim()) return empty;

  let parsed: { value: unknown; detected: Fmt };
  try {
    parsed = parseInput(text, source);
  } catch (err) {
    return {
      ...empty,
      detected: source === "auto" ? guessFormat(text) : source,
      error: normalizeError(err, text, t),
    };
  }

  const { value, detected } = parsed;
  if (value === undefined) {
    return {
      detected,
      output: "",
      outputFormat: null,
      error: null,
      note: t("tools.utility.json-yaml.noteEmpty"),
      valid: true,
    };
  }

  try {
    let lostNonFinite = false;
    const jsonReplacer = (_k: string, x: unknown) => {
      if (typeof x === "bigint") return `__B__${x}__`;
      if (typeof x === "number" && !Number.isFinite(x)) {
        lostNonFinite = true;
        return null;
      }
      return x;
    };
    const toJson = (v: unknown, sp?: number) =>
      JSON.stringify(v, jsonReplacer, sp).replace(/"__B__(-?\d+)__"/g, "$1");

    let output: string;
    let outputFormat: Fmt;
    const target: Mode =
      mode === "format" ? (detected === "json" ? "json" : "yaml") : mode;
    if (target === "minify") {
      output = toJson(value);
      outputFormat = "json";
    } else if (target === "json") {
      output = toJson(value, indent);
      outputFormat = "json";
    } else {
      output = YAML.stringify(value, { indent, lineWidth: 0 });
      outputFormat = "yaml";
    }
    const note = lostNonFinite
      ? t("tools.utility.json-yaml.noteNonFinite")
      : null;
    return { detected, output: output ?? "", outputFormat, error: null, note, valid: true };
  } catch {
    // Parsing succeeded but the value can't be serialized to JSON
    // (self-referential YAML anchors → circular structure). Report it as
    // valid-with-note rather than a JSON-worded parse error on valid YAML.
    return {
      detected,
      output: "",
      outputFormat: null,
      error: null,
      note: t("tools.utility.json-yaml.noteCircular"),
      valid: true,
    };
  }
}

/** Debounce a value so heavy re-computes don't fire on every keystroke. */
function useDebounced<T>(value: T, ms: number): T {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const id = window.setTimeout(() => setDebounced(value), ms);
    return () => window.clearTimeout(id);
  }, [value, ms]);
  return value === debounced ? value : debounced;
}

function Segmented<T extends string>({
  value,
  onChange,
  options,
  label,
}: {
  value: T;
  onChange: (v: T) => void;
  options: { value: T; label: ReactNode; title?: string }[];
  label: string;
}) {
  return (
    <div className="flex items-center gap-2">
      <span className="text-fg-muted text-xs">{label}</span>
      <div className={SEGMENTS}>
        {options.map((o) => (
          <button
            key={o.value}
            type="button"
            title={o.title}
            aria-pressed={value === o.value}
            onClick={() => onChange(o.value)}
            className={segment(value === o.value)}
          >
            {o.label}
          </button>
        ))}
      </div>
    </div>
  );
}

const TEXTAREA = "min-h-[360px] resize-y font-mono leading-relaxed";

const ACTIONS: { mode: Mode; key: string; icon: typeof Wand2 }[] = [
  { mode: "format", key: "format", icon: Wand2 },
  { mode: "json", key: "toJson", icon: Braces },
  { mode: "yaml", key: "toYaml", icon: FileCode2 },
  { mode: "minify", key: "minify", icon: Minimize2 },
];

export default function Tool() {
  const { t } = useTranslation();
  const toast = useToast();
  const [input, setInput] = useState("");
  const [source, setSource] = useState<Source>("auto");
  const [indent, setIndent] = useState(2);
  const [mode, setMode] = useState<Mode>("format");

  const debInput = useDebounced(input, 160);
  const result = useMemo(
    () => computeResult(debInput, source, indent, mode, t),
    [debInput, source, indent, mode, t],
  );

  const hasText = debInput.trim().length > 0;
  const frameLine =
    result.error?.line != null ? debInput.split(/\r?\n/)[result.error.line - 1] ?? "" : null;
  const caret = result.error?.col != null ? " ".repeat(Math.max(0, result.error.col - 1)) + "^" : null;
  const outLines = result.output ? result.output.split("\n").length : 0;

  const detectedLabel = (source === "auto" ? result.detected : source)?.toUpperCase();

  const download = () => {
    if (!result.output || !result.outputFormat) return;
    const ext = result.outputFormat === "json" ? "json" : "yaml";
    const type = result.outputFormat === "json" ? "application/json" : "text/yaml";
    const blob = new Blob([result.output], { type: `${type};charset=utf-8` });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `converted.${ext}`;
    a.click();
    URL.revokeObjectURL(url);
  };

  const useOutputAsInput = () => {
    if (!result.output) return;
    setInput(result.output);
    if (result.outputFormat) setSource(result.outputFormat);
    setMode("format");
    toast("success", t("tools.utility.json-yaml.movedToInput"));
  };

  return (
    <div className="space-y-4">
      {/* Toolbar */}
      <ToolCard>
        <div className="flex flex-wrap items-center gap-x-5 gap-y-3">
          <Segmented<Source>
            label={t("tools.utility.json-yaml.source")}
            value={source}
            onChange={setSource}
            options={[
              { value: "auto", label: t("tools.utility.json-yaml.auto"), title: t("tools.utility.json-yaml.autoHint") },
              { value: "json", label: "JSON" },
              { value: "yaml", label: "YAML" },
            ]}
          />
          <Segmented<string>
            label={t("tools.utility.json-yaml.indent")}
            value={String(indent)}
            onChange={(v) => setIndent(Number(v))}
            options={[
              { value: "2", label: "2" },
              { value: "4", label: "4" },
            ]}
          />

          <span className="flex-1" />

          <div className={cn(SEGMENTS, "flex-wrap")}>
            {ACTIONS.map((a) => (
              <button
                key={a.mode}
                type="button"
                aria-pressed={mode === a.mode}
                title={t(`tools.utility.json-yaml.${a.key}Hint`)}
                onClick={() => setMode(a.mode)}
                className={segment(mode === a.mode)}
              >
                <a.icon className="size-4" />
                {t(`tools.utility.json-yaml.${a.key}`)}
              </button>
            ))}
          </div>
        </div>
      </ToolCard>

      {/* Panes */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        {/* Input */}
        <ToolCard
          title={t("tools.utility.json-yaml.input")}
          right={
            <div className="flex items-center gap-2">
              {hasText &&
                (result.error ? (
                  <Badge tone="danger">
                    <CircleAlert className="size-3" />
                    {t("tools.utility.json-yaml.invalid", { format: detectedLabel ?? "" }).trim()}
                  </Badge>
                ) : (
                  <Badge tone="success">
                    <CircleCheck className="size-3" />
                    {t("tools.utility.json-yaml.valid", { format: result.detected?.toUpperCase() ?? "" }).trim()}
                  </Badge>
                ))}
              <span className="text-fg-subtle text-xs tabular-nums">
                {t("tools.utility.json-yaml.chars", { value: input.length.toLocaleString() })}
              </span>
            </div>
          }
        >
          <Textarea
            value={input}
            onChange={(e) => setInput(e.target.value)}
            placeholder={t("tools.utility.json-yaml.inputPlaceholder")}
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            data-gramm="false"
            aria-invalid={result.error ? true : undefined}
            className={TEXTAREA}
          />

          <div className="mt-2 flex flex-wrap items-center gap-1.5">
            <Button size="sm" variant="ghost" onClick={() => setInput(SAMPLE)}>
              <FlaskConical className="size-4" />
              {t("tools.utility.json-yaml.loadSample")}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setInput("")} disabled={!input}>
              <Trash2 className="size-4" />
              {t("tools.utility.json-yaml.clearInput")}
            </Button>
          </div>

          {result.error && (
            <div className="border-danger/40 bg-danger-soft mt-3 rounded-md border p-2.5">
              <div className="flex flex-wrap items-center gap-2">
                <CircleAlert className="text-danger size-4 shrink-0" />
                <span className="text-danger text-sm font-medium">{result.error.message}</span>
                {result.error.line != null && (
                  <Badge tone="danger" className="tabular-nums">
                    {result.error.col != null
                      ? t("tools.utility.json-yaml.lineCol", { line: result.error.line, col: result.error.col })
                      : t("tools.utility.json-yaml.line", { line: result.error.line })}
                  </Badge>
                )}
              </div>
              {frameLine != null && caret && (
                <div className="bg-surface mt-2 overflow-x-auto rounded-md p-2 font-mono text-xs">
                  <div className="text-fg whitespace-pre">{frameLine || " "}</div>
                  <div className="text-danger whitespace-pre">{caret}</div>
                </div>
              )}
            </div>
          )}
        </ToolCard>

        {/* Output */}
        <ToolCard
          title={t("tools.utility.json-yaml.output")}
          right={
            <div className="flex items-center gap-1.5">
              {result.outputFormat && (
                <Badge>{result.outputFormat.toUpperCase()}</Badge>
              )}
              <Button
                size="sm"
                variant="ghost"
                onClick={useOutputAsInput}
                disabled={!result.output}
                title={t("tools.utility.json-yaml.useAsInputHint")}
              >
                <ArrowLeftRight className="size-4" />
                {t("tools.utility.json-yaml.useAsInput")}
              </Button>
              <Button size="sm" variant="ghost" onClick={download} disabled={!result.output} title={t("tools.utility.json-yaml.downloadOutput")} aria-label={t("tools.utility.json-yaml.downloadOutput")}>
                <Download className="size-4" />
              </Button>
              <CopyIconButton value={result.output} label={t("tools.utility.json-yaml.copyOutput")} />
            </div>
          }
        >
          <Textarea
            readOnly
            value={result.output}
            placeholder={
              t(hasText ? "tools.utility.json-yaml.outputPlaceholderError" : "tools.utility.json-yaml.outputPlaceholder")
            }
            spellCheck={false}
            className={cn(TEXTAREA, "cursor-text")}
          />

          <div className="text-fg-subtle mt-2 flex min-h-[1.5rem] flex-wrap items-center gap-x-3 gap-y-1 text-xs">
            {result.note ? (
              <span className="text-fg-muted">{result.note}</span>
            ) : result.output ? (
              <>
                <span className="tabular-nums">{t("tools.utility.json-yaml.lines", { value: outLines.toLocaleString() })}</span>
                <span className="tabular-nums">{t("tools.utility.json-yaml.chars", { value: result.output.length.toLocaleString() })}</span>
                {mode === "minify" && input && (
                  <span className="tabular-nums">
                    {t("tools.utility.json-yaml.smaller", {
                      value: Math.max(0, 100 - Math.round((result.output.length / Math.max(1, input.length)) * 100)),
                    })}
                  </span>
                )}
              </>
            ) : (
              <span className="opacity-0">.</span>
            )}
          </div>
        </ToolCard>
      </div>
    </div>
  );
}

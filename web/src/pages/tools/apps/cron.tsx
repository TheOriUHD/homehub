import { useEffect, useMemo, useState, type ReactNode } from "react";
import cronstrue from "cronstrue";
import { CronExpressionParser } from "cron-parser";
import "cronstrue/locales/de";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { AlertCircle, CheckCircle2, Clock, Info, Wand2 } from "lucide-react";
import { cn } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { EmptyState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { CopyIconButton, ToolCard } from "../kit";

/**
 * Cron expression builder: a raw 5-field expression with a live plain-language
 * summary (cronstrue) and the next five local run times (cron-parser v5), plus
 * a preset builder that composes common schedules. Invalid input never throws:
 * both libraries are wrapped and surface a friendly inline error instead.
 */

const FIELD_KEYS = ["minute", "hour", "dom", "month", "dow"] as const;
const HOURS = Array.from({ length: 24 }, (_, i) => i);
const MINUTES = Array.from({ length: 60 }, (_, i) => i);
const DOMS = Array.from({ length: 31 }, (_, i) => i + 1);
const WEEKDAYS = [0, 1, 2, 3, 4, 5, 6];

const QUICK: { key: string; value: string }[] = [
  { key: "everyMinute", value: "* * * * *" },
  { key: "every5", value: "*/5 * * * *" },
  { key: "every15", value: "*/15 * * * *" },
  { key: "every30", value: "*/30 * * * *" },
  { key: "everyHour", value: "0 * * * *" },
];

const pad = (n: number | string) => String(n).padStart(2, "0");

type Parsed =
  | { state: "empty" }
  | { state: "error"; message: string }
  | { state: "ok"; human: string | null; runs: Date[] };

function parse(expr: string, locale: string, t: TFunction): Parsed {
  const value = expr.trim();
  if (!value) return { state: "empty" };

  // Human summary is best-effort — a valid schedule can still fail to render.
  let human: string | null = null;
  try {
    human = cronstrue.toString(value, { use24HourTimeFormat: true, throwExceptionOnParseError: true, locale });
  } catch {
    human = null;
  }

  // cron-parser is authoritative for validity: if it can't schedule it, it's invalid.
  try {
    const it = CronExpressionParser.parse(value);
    const runs: Date[] = [];
    for (let i = 0; i < 5; i++) runs.push(it.next().toDate());
    return { state: "ok", human, runs };
  } catch (e) {
    const raw = e instanceof Error ? e.message : String(e);
    return { state: "error", message: raw.replace(/^Error:\s*/i, "") || t("tools.utility.cron.invalidExpression") };
  }
}

function relative(target: Date, now: number, t: TFunction): string {
  let s = Math.round((target.getTime() - now) / 1000);
  if (s < 0) s = 0;
  if (s < 60) return t("tools.utility.cron.inSeconds", { s });
  const m = Math.round(s / 60);
  if (m < 60) return t("tools.utility.cron.inMinutes", { m });
  const h = Math.floor(m / 60);
  const mr = m % 60;
  if (h < 24) return mr ? t("tools.utility.cron.inHoursMinutes", { h, m: mr }) : t("tools.utility.cron.inHours", { h });
  const d = Math.floor(h / 24);
  const hr = h % 24;
  return hr ? t("tools.utility.cron.inDaysHours", { d, h: hr }) : t("tools.utility.cron.inDays", { d });
}

const absLabel = (d: Date) =>
  d.toLocaleString(undefined, {
    weekday: "short",
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });

function PickerSelect({
  label,
  value,
  onChange,
  width = "w-20",
  children,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  width?: string;
  children: ReactNode;
}) {
  return (
    <label className="block">
      <span className="text-fg-muted mb-1 block text-xs">{label}</span>
      <div className={width}>
        <Select value={value} onValueChange={onChange}>
          <SelectTrigger>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>{children}</SelectContent>
        </Select>
      </div>
    </label>
  );
}

export default function CronTool() {
  const { t, i18n } = useTranslation();
  const locale = i18n.language.startsWith("de") ? "de" : "en";
  const [expr, setExpr] = useState("*/5 * * * *");
  const [hour, setHour] = useState("9");
  const [minute, setMinute] = useState("0");
  const [dow, setDow] = useState("1");
  const [dom, setDom] = useState("1");
  const [now, setNow] = useState(() => Date.now());

  // Advance "now" every 30s so the schedule re-seeds and the relative "in …" labels stay honest.
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(id);
  }, []);

  const result = useMemo(() => parse(expr, locale, t), [expr, now, locale, t]);
  const parts = result.state === "ok" ? expr.trim().split(/\s+/) : [];

  const time = `${pad(hour)}:${pad(minute)}`;
  const dailyExpr = `${minute} ${hour} * * *`;
  const weeklyExpr = `${minute} ${hour} * * ${dow}`;
  const monthlyExpr = `${minute} ${hour} ${dom} * *`;

  const validity =
    result.state === "ok"
      ? { tone: "success" as const, label: t("tools.utility.cron.valid"), icon: CheckCircle2 }
      : result.state === "error"
        ? { tone: "danger" as const, label: t("tools.utility.cron.invalid"), icon: AlertCircle }
        : { tone: "neutral" as const, label: t("tools.utility.cron.empty"), icon: Info };

  return (
    <div className="space-y-4">
      {/* ── Expression ─────────────────────────────────────────────── */}
      <ToolCard
        title={t("tools.utility.cron.expression")}
        right={
          <div className="flex items-center gap-1.5">
            <Badge tone={validity.tone}>
              <validity.icon className="size-3" />
              {validity.label}
            </Badge>
            <CopyIconButton value={expr} label={t("tools.utility.cron.copyExpression")} />
          </div>
        }
      >
        <Field
          label={t("tools.utility.cron.cronExpression")}
          hint={result.state === "error" ? undefined : t("tools.utility.cron.fieldsHint")}
          error={result.state === "error" ? result.message : undefined}
        >
          {(p) => (
            <Input
              {...p}
              value={expr}
              onChange={(e) => setExpr(e.target.value)}
              spellCheck={false}
              autoComplete="off"
              autoCapitalize="off"
              placeholder="*/5 * * * *"
              className="font-mono"
            />
          )}
        </Field>

        {/* Field breakdown — decompose a well-formed expression token by token. */}
        {parts.length === 5 && (
          <div className="mt-3 grid grid-cols-5 gap-2">
            {parts.map((tok, i) => (
              <div key={i} className="border-edge bg-bg-subtle rounded-md border px-2 py-1 text-center">
                <div className="text-fg-muted truncate text-xs">{t(`tools.utility.cron.fieldShort.${FIELD_KEYS[i]}`)}</div>
                <div className={cn("truncate font-mono text-sm", tok === "*" ? "text-fg-subtle" : "text-fg font-semibold")}>
                  {tok}
                </div>
              </div>
            ))}
          </div>
        )}

        {/* Plain-language summary. */}
        <div
          className={cn(
            "mt-3 flex items-start gap-2 rounded-md px-3 py-2 text-sm",
            result.state === "ok" && "bg-bg-subtle text-fg",
            result.state === "error" && "bg-danger-soft text-danger-soft-fg",
            result.state === "empty" && "bg-bg-subtle text-fg-muted",
          )}
        >
          {result.state === "ok" ? (
            <>
              <CheckCircle2 className="text-success mt-px size-4 shrink-0" />
              <span className="font-medium">{result.human ?? t("tools.utility.cron.noSummary")}</span>
            </>
          ) : result.state === "error" ? (
            <>
              <AlertCircle className="mt-px size-4 shrink-0" />
              <span>{t("tools.utility.cron.invalidBody")}</span>
            </>
          ) : (
            <>
              <Info className="mt-px size-4 shrink-0" />
              <span>{t("tools.utility.cron.emptyBody")}</span>
            </>
          )}
        </div>
      </ToolCard>

      <div className="grid items-start grid-cols-1 gap-4 lg:grid-cols-2">
        {/* ── Presets / builder ────────────────────────────────────── */}
        <ToolCard
          title={
            <span className="flex items-center gap-1.5">
              <Wand2 className="text-fg-muted size-4" />
              {t("tools.utility.cron.presets")}
            </span>
          }
        >
          <p className="text-fg-muted mb-2 text-xs">{t("tools.utility.cron.interval")}</p>
          <div className="flex flex-wrap gap-2">
            {QUICK.map((q) => (
              <Button
                key={q.value}
                size="sm"
                variant={expr.trim() === q.value ? "primary" : "secondary"}
                onClick={() => setExpr(q.value)}
              >
                {t(`tools.utility.cron.${q.key}`)}
              </Button>
            ))}
          </div>

          <div className="border-edge my-4 border-t" />

          <p className="text-fg-muted mb-2 text-xs">{t("tools.utility.cron.fixedTime")}</p>
          <div className="mb-3 flex items-end gap-2">
            <PickerSelect label={t("tools.utility.cron.field.hour")} value={hour} onChange={setHour}>
              {HOURS.map((h) => (
                <SelectItem key={h} value={String(h)}>
                  {pad(h)}
                </SelectItem>
              ))}
            </PickerSelect>
            <span className="text-fg-subtle pb-1.5 text-sm">:</span>
            <PickerSelect label={t("tools.utility.cron.field.minute")} value={minute} onChange={setMinute}>
              {MINUTES.map((m) => (
                <SelectItem key={m} value={String(m)}>
                  {pad(m)}
                </SelectItem>
              ))}
            </PickerSelect>
          </div>

          <div className="space-y-2">
            {/* Daily */}
            <div className="border-edge flex flex-wrap items-center gap-2 rounded-md border p-2">
              <span className="text-fg text-sm font-medium">{t("tools.utility.cron.daily")}</span>
              <span className="text-fg-muted text-sm">{t("tools.utility.cron.dailyAt", { time })}</span>
              <span className="flex-1" />
              <code className="text-fg-subtle font-mono text-xs">{dailyExpr}</code>
              <Button size="sm" variant="secondary" onClick={() => setExpr(dailyExpr)}>
                {t("tools.utility.cron.use")}
              </Button>
            </div>

            {/* Weekly */}
            <div className="border-edge flex flex-wrap items-center gap-2 rounded-md border p-2">
              <span className="text-fg text-sm font-medium">{t("tools.utility.cron.weekly")}</span>
              <span className="text-fg-muted text-sm">{t("tools.utility.cron.on")}</span>
              <div className="w-32">
                <Select value={dow} onValueChange={setDow}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {WEEKDAYS.map((d) => (
                      <SelectItem key={d} value={String(d)}>
                        {t(`tools.utility.cron.weekday.${d}`)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <span className="text-fg-muted text-sm">{t("tools.utility.cron.at", { time })}</span>
              <span className="flex-1" />
              <code className="text-fg-subtle font-mono text-xs">{weeklyExpr}</code>
              <Button size="sm" variant="secondary" onClick={() => setExpr(weeklyExpr)}>
                {t("tools.utility.cron.use")}
              </Button>
            </div>

            {/* Monthly */}
            <div className="border-edge flex flex-wrap items-center gap-2 rounded-md border p-2">
              <span className="text-fg text-sm font-medium">{t("tools.utility.cron.monthly")}</span>
              <span className="text-fg-muted text-sm">{t("tools.utility.cron.onDay")}</span>
              <div className="w-20">
                <Select value={dom} onValueChange={setDom}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {DOMS.map((d) => (
                      <SelectItem key={d} value={String(d)}>
                        {d}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <span className="text-fg-muted text-sm">{t("tools.utility.cron.at", { time })}</span>
              <span className="flex-1" />
              <code className="text-fg-subtle font-mono text-xs">{monthlyExpr}</code>
              <Button size="sm" variant="secondary" onClick={() => setExpr(monthlyExpr)}>
                {t("tools.utility.cron.use")}
              </Button>
            </div>
          </div>
        </ToolCard>

        {/* ── Next runs ────────────────────────────────────────────── */}
        <ToolCard
          title={
            <span className="flex items-center gap-1.5">
              <Clock className="text-fg-muted size-4" />
              {t("tools.utility.cron.nextRuns")}
            </span>
          }
        >
          {result.state === "ok" ? (
            <Table>
              <TBody>
                {result.runs.map((d, i) => {
                  const label = absLabel(d);
                  return (
                    <TR key={i}>
                      <TD className="text-fg-muted w-6 pl-0 text-right text-xs">{i + 1}</TD>
                      <TD className="text-fg font-mono text-xs whitespace-nowrap">{label}</TD>
                      <TD className="text-fg-muted hidden text-right text-xs whitespace-nowrap sm:table-cell">{relative(d, now, t)}</TD>
                      <TD className="w-8 pr-0 text-right">
                        <CopyIconButton value={label} label={t("tools.utility.cron.copyRunTime")} />
                      </TD>
                    </TR>
                  );
                })}
              </TBody>
            </Table>
          ) : (
            <EmptyState title={t(result.state === "error" ? "tools.utility.cron.runsError" : "tools.utility.cron.runsEmpty")} />
          )}
          <p className="text-fg-subtle mt-2 text-xs">{t("tools.utility.cron.localTime")}</p>
        </ToolCard>
      </div>

      {/* ── Field reference ──────────────────────────────────────────── */}
      <ToolCard
        title={
          <span className="flex items-center gap-1.5">
            <Info className="text-fg-muted size-4" />
            {t("tools.utility.cron.fieldReference")}
          </span>
        }
      >
        <Table>
          <THead>
            <TR>
              <TH className="pl-0">{t("tools.utility.cron.position")}</TH>
              <TH>{t("tools.utility.cron.fieldColumn")}</TH>
              <TH>{t("tools.utility.cron.allowedValues")}</TH>
            </TR>
          </THead>
          <TBody>
            {FIELD_KEYS.map((key, i) => (
              <TR key={key}>
                <TD className="text-fg-muted pl-0 text-xs">{i + 1}</TD>
                <TD>{t(`tools.utility.cron.field.${key}`)}</TD>
                <TD className="font-mono text-xs">{t(`tools.utility.cron.values.${key}`)}</TD>
              </TR>
            ))}
          </TBody>
        </Table>
        <div className="text-fg-muted mt-3 flex flex-wrap gap-x-4 gap-y-1 text-xs">
          <span>
            <code className="text-fg font-mono">*</code> {t("tools.utility.cron.symbolAny")}
          </span>
          <span>
            <code className="text-fg font-mono">,</code> {t("tools.utility.cron.symbolList")}
          </span>
          <span>
            <code className="text-fg font-mono">-</code> {t("tools.utility.cron.symbolRange")}
          </span>
          <span>
            <code className="text-fg font-mono">/</code> {t("tools.utility.cron.symbolStep")}
          </span>
        </div>
      </ToolCard>
    </div>
  );
}

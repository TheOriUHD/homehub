import type { TFunction } from "i18next";

/**
 * Routine schedules are five-field cron on the server. The editor offers the
 * shapes people actually want and keeps raw cron for the rest; these convert
 * between the two and describe a schedule in the reader's language (the
 * server's scheduleText is English only).
 */
export type Preset = "daily" | "weekdays" | "weekly" | "monthly" | "custom";

export type ScheduleForm = {
  preset: Preset;
  time: string; // HH:MM
  weekday: number; // 0 = Sunday
  monthDay: number; // 1..31
  cron: string;
};

const pad = (n: number) => String(n).padStart(2, "0");

export function defaultSchedule(): ScheduleForm {
  return { preset: "daily", time: "08:00", weekday: 1, monthDay: 1, cron: "0 8 * * *" };
}

/** Reads a cron expression back into the preset it came from, if any. */
export function parseSchedule(cron: string): ScheduleForm {
  const base = { ...defaultSchedule(), cron };
  const f = cron.trim().split(/\s+/);
  if (f.length !== 5) return { ...base, preset: "custom" };
  const [mi, h, dom, mon, dow] = f;
  const minute = Number(mi);
  const hour = Number(h);
  if (!/^\d+$/.test(mi) || !/^\d+$/.test(h) || minute > 59 || hour > 23 || mon !== "*") {
    return { ...base, preset: "custom" };
  }
  const time = `${pad(hour)}:${pad(minute)}`;
  if (dom === "*" && dow === "*") return { ...base, preset: "daily", time };
  if (dom === "*" && (dow === "1-5" || dow.toUpperCase() === "MON-FRI")) return { ...base, preset: "weekdays", time };
  if (dom === "*" && /^[0-7]$/.test(dow)) return { ...base, preset: "weekly", time, weekday: Number(dow) % 7 };
  if (dow === "*" && /^\d+$/.test(dom) && Number(dom) >= 1 && Number(dom) <= 31) {
    return { ...base, preset: "monthly", time, monthDay: Number(dom) };
  }
  return { ...base, preset: "custom" };
}

/** The cron expression a form stands for. */
export function scheduleCron(s: ScheduleForm): string {
  if (s.preset === "custom") return s.cron.trim().split(/\s+/).join(" ");
  const [h, m] = (s.time || "00:00").split(":").map((x) => Number(x) || 0);
  switch (s.preset) {
    case "daily":
      return `${m} ${h} * * *`;
    case "weekdays":
      return `${m} ${h} * * 1-5`;
    case "weekly":
      return `${m} ${h} * * ${s.weekday}`;
    case "monthly":
      return `${m} ${h} ${s.monthDay} * *`;
  }
}

/** Weekday names in the UI language, Sunday first like cron. */
export function weekdayNames(locale: string | undefined): string[] {
  // 2023-01-01 was a Sunday.
  return Array.from({ length: 7 }, (_, i) =>
    new Date(Date.UTC(2023, 0, 1 + i, 12)).toLocaleDateString(locale, { weekday: "long", timeZone: "UTC" }),
  );
}

/** A schedule in words, e.g. "Weekdays at 08:00"; the cron itself when it has no simpler shape. */
export function describeSchedule(cron: string, t: TFunction, locale: string | undefined): string {
  const s = parseSchedule(cron);
  switch (s.preset) {
    case "daily":
      return t("assistantHub.routines.when.daily", { time: s.time });
    case "weekdays":
      return t("assistantHub.routines.when.weekdays", { time: s.time });
    case "weekly":
      return t("assistantHub.routines.when.weekly", { day: weekdayNames(locale)[s.weekday], time: s.time });
    case "monthly":
      return t("assistantHub.routines.when.monthly", { day: s.monthDay, time: s.time });
    default:
      return t("assistantHub.routines.when.custom", { cron });
  }
}

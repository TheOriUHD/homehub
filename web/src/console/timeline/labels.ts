// Readable names for metric series: "CPU", "Memory used", "Temperature"
// instead of "cpu", "mem_used", "temperature". Known metrics come from the
// locale files; anything else is the key with its underscores turned into
// spaces.
import type { TFunction } from "i18next";

export function metricLabel(t: TFunction, metric: string): string {
  const key = `console.timeline.metricName.${metric}`;
  const hit = t(key);
  if (hit !== key) return hit;
  const words = metric.replace(/_/g, " ").trim();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

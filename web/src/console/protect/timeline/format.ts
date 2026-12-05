// Clock formatting for the Protect pages and the timeline: 24-hour, in the
// UI language, the way UniFi Protect prints it.
import i18n from "@/lib/i18n";

const locale = () => (i18n.language?.startsWith("de") ? "de-DE" : "en-GB");

/** "14:30". */
export function fmtTime(ms: number): string {
  return new Date(ms).toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit", hour12: false });
}

/** "14:30:07". */
export function fmtTimeSec(ms: number): string {
  return new Date(ms).toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
}

/** "Nov 14, 2026" / "14. Nov. 2026". */
export function fmtDate(ms: number): string {
  return new Date(ms).toLocaleDateString(i18n.language?.startsWith("de") ? "de-DE" : "en-US", {
    month: "short",
    day: "numeric",
    year: "numeric",
  });
}

const pad = (n: number) => String(n).padStart(2, "0");

/** The stamp UniFi burns into video: "2026-11-14 20:09:32". */
export function fmtStamp(ms: number): string {
  const d = new Date(ms);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

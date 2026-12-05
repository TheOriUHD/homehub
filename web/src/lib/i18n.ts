import i18n from "i18next";
import { initReactI18next } from "react-i18next";
import en from "@/locales/en.json";
import de from "@/locales/de.json";

// English ships built-in; German is a complete translation. A choice persists
// client-side (hh-lang); until someone makes one, the browser's language
// decides, which is all a visitor to the public landing page ever has.
// The console's areas keep their strings in src/locales/console/<area>.<lang>.json
// so each can be worked on alone; they land under console.<area>.
const areaFiles = import.meta.glob<Record<string, unknown>>("../locales/console/*.json", { eager: true, import: "default" });
function consoleStrings(lang: string): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const [file, strings] of Object.entries(areaFiles)) {
    const m = /\/([\w-]+)\.(\w+)\.json$/.exec(file);
    if (m && m[2] === lang) out[m[1]] = strings;
  }
  return out;
}

export const resources = {
  en: { translation: { ...en, console: consoleStrings("en") } },
  de: { translation: { ...de, console: consoleStrings("de") } },
} as const;

let stored: string | null = null;
try {
  stored = localStorage.getItem("hh-lang");
} catch {
  /* private mode */
}
const browser = navigator.language?.toLowerCase().startsWith("de") ? "de" : "en";

void i18n.use(initReactI18next).init({
  resources,
  lng: stored && stored in resources ? stored : browser,
  fallbackLng: "en",
  interpolation: {
    // React already escapes rendered strings.
    escapeValue: false,
  },
});

document.documentElement.lang = i18n.language;
i18n.on("languageChanged", (lang) => {
  document.documentElement.lang = lang;
});

export default i18n;

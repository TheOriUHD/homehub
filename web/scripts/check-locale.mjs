#!/usr/bin/env node
// Wording rules from the 0.3.0 spec, enforced so they stay true: every string
// in both languages, the same placeholders in both, no em dashes, no
// exclamation marks, and nothing over 120 characters outside the step-by-step
// guides, which are documentation.
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const dir = path.join(path.dirname(fileURLToPath(import.meta.url)), "..", "src", "locales");
const load = (l) => JSON.parse(fs.readFileSync(path.join(dir, `${l}.json`), "utf8"));
const flat = (o, p = "", out = {}) => {
  for (const [k, v] of Object.entries(o)) {
    const key = p ? `${p}.${k}` : k;
    if (v && typeof v === "object") flat(v, key, out);
    else out[key] = v;
  }
  return out;
};
// The console's per-area files, merged under console.<area> as i18n.ts does.
const areaDir = path.join(dir, "console");
const withAreas = (lang, base) => {
  const out = { ...base, console: {} };
  if (fs.existsSync(areaDir)) {
    for (const f of fs.readdirSync(areaDir)) {
      const m = /^([\w-]+)\.(\w+)\.json$/.exec(f);
      if (m && m[2] === lang) out.console[m[1]] = JSON.parse(fs.readFileSync(path.join(areaDir, f), "utf8"));
    }
  }
  return out;
};
const en = flat(withAreas("en", load("en")));
const de = flat(withAreas("de", load("de")));
const guide = /^assistant\.guide\./;
const holders = (s) => [...String(s).matchAll(/\{\{\s*(\w+)/g)].map((m) => m[1]).sort().join();

const problems = [];
for (const k of Object.keys(en)) if (!(k in de)) problems.push(`missing in de: ${k}`);
for (const k of Object.keys(de)) if (!(k in en)) problems.push(`missing in en: ${k}`);
for (const [lang, strings] of [["en", en], ["de", de]]) {
  for (const [k, v] of Object.entries(strings)) {
    if (typeof v !== "string") continue;
    if (v.includes("—")) problems.push(`em dash (${lang}): ${k}`);
    if (/!(\s|$)/.test(v) && !v.includes("`")) problems.push(`exclamation mark (${lang}): ${k}`);
    if (v.length > 120 && !guide.test(k)) problems.push(`over 120 characters (${lang}, ${v.length}): ${k}`);
  }
}
for (const k of Object.keys(en)) {
  if (k in de && holders(en[k]) !== holders(de[k])) problems.push(`placeholders differ: ${k}`);
}
if (problems.length) {
  console.error(problems.join("\n"));
  console.error(`\n${problems.length} wording problem(s).`);
  if (!process.argv.includes("--report")) process.exit(1);
} else {
  console.log(`Wording check passed: ${Object.keys(en).length} strings in both languages.`);
}

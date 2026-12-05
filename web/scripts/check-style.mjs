#!/usr/bin/env node
// Fails on class names the design system bans. See "Design system" in the
// 0.3.0 spec. Run from web/: `npm run check:style`.
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const src = path.join(here, "..", "src");

const rules = {
  gradient: /\bbg-(gradient|linear|radial|conic)-/g, // Tailwind 4 spells it bg-linear-*
  "backdrop-blur": /\bbackdrop-blur/g,
  "animate-ping": /\banimate-ping\b/g,
  "hover:scale": /\bhover:-?scale/g,
  "rounded-full": /\brounded-full\b/g,
};

// The only files allowed to draw a circle. Everything else uses these
// components: StatusDot, Avatar, Switch.
const roundAllowed = new Set(["ui/badge.tsx", "ui/avatar.tsx", "ui/switch.tsx"]);

// The console copies UniFi OS, which draws round dots, round toggles and a
// blurred chip over video. Its own rules live in src/console/README.md.
const consoleExempt = new Set(["rounded-full", "backdrop-blur"]);

function walk(dir) {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const full = path.join(dir, e.name);
    if (e.isDirectory()) return walk(full);
    return /\.tsx?$/.test(e.name) && !e.name.endsWith(".d.ts") ? [full] : [];
  });
}

const found = {};
for (const file of walk(src)) {
  const rel = path.relative(src, file).split(path.sep).join("/");
  const text = fs.readFileSync(file, "utf8");
  for (const [rule, re] of Object.entries(rules)) {
    if (rule === "rounded-full" && roundAllowed.has(rel)) continue;
    if (rel.startsWith("console/") && consoleExempt.has(rule)) continue;
    const n = text.match(re)?.length ?? 0;
    if (n > 0) (found[rel] ??= {})[rule] = n;
  }
}

const failures = Object.entries(found).flatMap(([rel, counts]) =>
  Object.entries(counts).map(([rule, n]) => `${rel}: ${n} ${rule}`),
);
if (failures.length > 0) {
  console.error("Banned classes (StatusDot, Avatar and Switch are the only round things):");
  for (const line of failures) console.error(`  ${line}`);
  process.exit(1);
}
console.log("Style check passed.");

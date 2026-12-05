// A deploy changes the bundle's hashed name, but a tab that is already open
// keeps running the old code: the app never reloads itself while you move
// around in it. Phones keep tabs for days, so a fix could stay invisible.
// This checks the served index.html when the tab comes back to the front and
// every ten minutes. A newer build reloads at once when the tab returns from
// the background (nothing is being typed then) and otherwise on the next page
// change, so no half-filled form is ever thrown away.
import type { AnyRouter } from "@tanstack/react-router";

const RE = /\/assets\/index-[\w-]+\.js/;

function running(): string | null {
  for (const s of document.querySelectorAll<HTMLScriptElement>("script[src]")) {
    const m = RE.exec(s.src);
    if (m) return m[0];
  }
  return null;
}

async function served(): Promise<string | null> {
  try {
    const res = await fetch("/", { cache: "no-store", credentials: "same-origin" });
    if (!res.ok) return null;
    return RE.exec(await res.text())?.[0] ?? null;
  } catch {
    return null;
  }
}

export function watchForNewBuild(router: AnyRouter) {
  const mine = running();
  if (!mine) return; // the dev server has no hashed bundle
  let stale = false;
  let checking = false;
  const check = async (returning: boolean) => {
    if (checking) return;
    checking = true;
    const now = await served();
    checking = false;
    if (now && now !== mine) {
      stale = true;
      if (returning) window.location.reload();
    }
  };
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") void check(true);
  });
  window.addEventListener("pageshow", (e) => {
    if (e.persisted) void check(true); // back from Safari's page cache
  });
  window.setInterval(() => void check(false), 10 * 60_000);
  router.subscribe("onResolved", () => {
    if (stale) window.location.reload();
  });
}

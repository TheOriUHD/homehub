export const DEFAULT_NEXT = "/overview";

function safeText(value: string): boolean {
  if (!value.startsWith("/") || value.startsWith("//") || value.includes("\\")) return false;
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f-\u009f]/.test(value)) return false;
  const path = value.split(/[?#]/, 1)[0] ?? "";
  return !path.split("/").some((segment) => segment === "." || segment === "..");
}

/** The path to land on after sign-in. Mirrors auth.SafeNext on the server. */
export function safeNext(raw: string | null | undefined): string {
  if (!raw || raw.length > 2048 || !safeText(raw)) return DEFAULT_NEXT;
  try {
    return safeText(decodeURIComponent(raw.split(/[?#]/, 1)[0] ?? "")) ? raw : DEFAULT_NEXT;
  } catch {
    return DEFAULT_NEXT;
  }
}

/** The login page, coming back to path afterwards. */
export function loginPath(path: string): string {
  return `/login?next=${encodeURIComponent(path)}`;
}

/** Reads the given query parameters once and removes them from the address bar. */
export function takeQueryParams(...names: string[]): URLSearchParams {
  const url = new URL(window.location.href);
  const found = new URLSearchParams();
  for (const name of names) {
    const value = url.searchParams.get(name);
    if (value !== null) {
      found.set(name, value);
      url.searchParams.delete(name);
    }
  }
  if ([...found.keys()].length > 0) window.history.replaceState(window.history.state, "", url);
  return found;
}

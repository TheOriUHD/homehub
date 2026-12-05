/**
 * The app's look, chosen by an admin for everyone (Settings, General). The
 * server stamps it on <html> with every page load and index.html's first
 * script defaults it to glass, so it is fixed for the life of the page: a
 * change takes effect on the next load, which is why this is a constant and
 * not a hook.
 */
export type Look = "classic" | "glass" | "console";

const stamped = document.documentElement.dataset.look;
export const LOOK: Look = stamped === "classic" || stamped === "console" ? stamped : "glass";

/** Liquid Glass: Glisse panes and controls, the WebGL bend, dark only. */
export const GLASS = LOOK === "glass";

/** The console: HomeHub as a UniFi OS style console, with apps, a rail and filter sidebars. */
export const CONSOLE = LOOK === "console";

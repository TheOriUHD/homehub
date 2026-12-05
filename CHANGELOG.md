# Changelog

## 0.9.0 (branch `unifi-console`)

**Downloader**, under Utilities in every look. Paste links from Reddit, X,
RedGIFs or almost any other site and get the media back at the highest quality
the source offers, ready for a phone.

- Console look on phones: the bottom bar ends in More, a sheet with every page
  of the app (Utilities, Updates, History, Backups...), the other apps and the
  console's own pages, so nothing needs the desktop rail any more. The header
  shows icons only below 640 px and no longer runs off the screen.
- Open tabs pick up a deploy: the app compares its bundle with the served one
  when the tab returns to the front and every ten minutes, and reloads (at
  once when coming back from the background, otherwise on the next page
  change). Phones kept running the old build for days.
- The assistant button floats above the console's bottom bar instead of on it.
- Device tokens for installed apps (the iOS app): `POST /api/auth/devices`
  from a signed-in session returns a token shown once, which the app sends as
  `Authorization: Bearer` on every request, the `/api/ws` upgrade included. It
  is a session row with the device's name, platform and model: listed under
  Account > Sessions as "<name> (app)", revoked like any session, no 90-day
  cap but expires after 180 days unused, and it cannot issue another token.
- Console look on phones: the header names the page you are on instead of
  four unlabeled app icons, and tapping it opens the sheet with every page and
  app. The bottom bar shows the current page in its fourth place when it is
  not one of the first four, so it never just lights "More". Wide tables
  scroll sideways inside their card instead of being cut off.
- Downloader, Save to Photos in bulk: the share sheet takes parts of at most
  400 MB (a larger file goes alone), one tap each, and only the part about to
  be saved and the next one are fetched ahead. 31 videos of 1.6 GB in one
  sheet failed on an iPhone, and holding them all kept the tab near its memory
  limit. A failed share is logged on the server with the browser's error,
  counts and bytes, never names.
- Downloader ZIP: the button asks for a link and goes to it. The link carries a
  token for six hours instead of needing the session, which a phone's download
  manager may not send, and the archive has an exact Content-Length (entries
  stored, CRCs computed first), so Chrome no longer shows 0 bytes throughout.
- PatchPilot schedules can start after another schedule instead of at a set
  time: a set number of minutes after a scheduled run of that schedule ended
  in success. A failed, partial or cancelled run skips the round with the
  reason on the schedule, a run started by hand is not followed, and a round
  more than six hours late is skipped. Two Proxmox nodes patch one after the
  other, the second only once the first is back and healthy.
- PatchPilot pre-flight holds a run that concerns a Proxmox cluster while any
  of its nodes is offline. Two nodes and a QDevice stay quorate with one node
  down, so the quorum check alone let the other node reboot into lost quorum.
- PatchPilot waits up to 20 minutes (was 10) for a rebooted host to come back:
  a Proxmox node can first spend minutes moving HA guests away, then POST.
- PatchPilot finishes a run whose reboot took HomeHub down with it (HomeHub in
  a guest of the node it patches). The reboot is recorded with the old boot ID
  before it goes out; the next start waits for the new boot ID, runs the
  health check and closes the host and the run, instead of failing it as
  "interrupted". Hosts after it in that run are closed as skipped. A marker
  older than three hours is closed the old way.
- PatchPilot: a new kernel now counts as "reboot required" on Debian and
  Proxmox hosts. They never create `/var/run/reboot-required` (that is
  Ubuntu's update-notifier), so a node that installed a kernel kept running
  the old one. The check compares the running kernel with the newest installed
  one of the same flavour, or with the Proxmox boot pin when one is set.
- X posts that yt-dlp cannot see (age-restricted media hides from guest
  access) are fetched through fxtwitter's public API instead, original
  quality, photos at full size. The files still come straight from X's CDN.
- Save to Photos: the share sheet gets short plain file names, the background
  fetch stops at 1.5 GiB and the rest is fetched on the tap, so any number of
  files go through one sheet without filling a phone's memory.
- No friction: a Paste button reads the clipboard, pasting into the box (or
  anywhere on the page) adds the links at once, with no Enter and no new line.
  Messy text is fine: every link in it is found, repeats are skipped.
  `/tools/download?url=` accepts a link from a share shortcut.
- Videos come with their sound at the best resolution; photos and audio are
  kept byte for byte. A file a phone cannot play is fixed, and only as far as
  needed: 4K VP9 or AV1 becomes H.264 (HDR stays 10-bit HEVC), Opus becomes
  AAC, WebP and AVIF become PNG, animated WebP becomes a looping video, and
  a picture too large for a phone's decoder is scaled into it. Everything else
  is moved untouched.
- Save to Photos: the files are fetched in the background as they finish, so
  one tap opens the iOS share sheet with all of them and its Save button. Files
  too large to hold at once are shared in parts. On other phones the same
  button shares or saves to the gallery.
- Or download one file, the selection, or everything as one ZIP.
- Safety: the extractors run as an unprivileged user and reach the network only
  through a loopback proxy that refuses private, loopback, link-local and
  Tailscale addresses (checked at connection time, so redirects and DNS tricks
  cannot get past it); a link may not fill the disk; downloads stay 24 hours
  and are not part of backups.
- yt-dlp is installed from the page by an admin (it is fetched from its
  releases and checked against their published SHA-256 before it is used) and
  updated the same way when a site changes. Without it, photos and direct file
  links still work.

## 0.8.2 (branch `unifi-console`)

The public landing page has a console version: the console header with Sign
In (or Open HomeHub), a site summary card with the hour bar, an availability
panel in UniFi's internet-bar style, Needs Attention, and one dense table of
the published systems with their 24-hour strips. Only what the public
endpoint already publishes; no edit controls. Classic and Liquid Glass keep
their landing pages.

## 0.8.1 (branch `unifi-console`)

The Network app can change the switch, with an admin key. Port on/off, VLAN
membership and descriptions go through the switch's own safe path (MCP): it
undoes the change after 120 s unless HomeHub has re-read the switch and seen
it working. Device names, Wake-on-LAN, the locate LED and fan settings apply
directly. Every change is shown in full and confirmed first, runs one at a
time, shows its countdown on every Network page, and lands in HomeHub's audit
log. Never changeable from HomeHub: the uplink, HomeHub's own port, the
management VLAN and address, spanning tree, HTTPS, keys, firmware and reboot.

The switch is drawn from its 3D model straight on (orthographic, transparent),
on Topology and the dashboard, with its LEDs placed from the model's layout.

## 0.8.0 (branch `unifi-console`)

The console's **Network** app: the core switch (ClusterPH Core, OpenWrt with
the switchui app) inside HomeHub, built from the switch UI's own components
and design notes. Dashboard, Topology, Ports, Client Devices, Networks and
Events, all read-only; a port or client opens a side panel.

The new `switchui` system type talks to the switch with a read-only API key,
strictly along the switch agent's rules: one session reused, one call at a
time on a fixed polling plan, no backup download, no writes, a hard stop on a
refused key. HomeHub keeps the switch's 5 s port traffic, CPU, memory and
temperature in its metrics store, and the switch's log and events for 30 days
(the switch itself keeps 1 to 24 hours), so the Timeline can use them. Link
loss, flapping, heat, fan and self-check problems raise signals.

## 0.7.6 (branch `unifi-console`)

Timeline panels are cards in one 12-column grid: drag a card's grip to move
it, drag its bottom-right corner to resize it (snapping to columns and 56 px
rows; keyboard works too). Sizes and order are kept in the browser and travel
with the share link. Phones get one column, still reorderable.

## 0.7.5 (branch `unifi-console`)

Recorded video no longer gets stuck on the 320 px preview frames after a
scrub. Zimmer PH records 7680x2160 at H.264 level 15.0 in daytime (about
10:00 to 15:30 today), which browsers refuse; touching that footage killed
the player for good. Now the player says why that stretch will not play and
rebuilds as soon as the playhead moves on. Also: 0.7.3's download pause while
dragging is gone (it could leave the player idle after a far jump; the smaller
buffer is what saved the downloads), and a Timeline camera tolerates up to 3 s
of drift instead of re-seeking every couple of seconds, which made it stutter.

## 0.7.4 (branch `unifi-console`)

The Timeline has one timeline: the scrubber. Home Assistant sensors and
metrics are now compact readouts of the moment under the playhead (value,
unit, a change hint like "up 0.4 °C in 5 min" or "on for 12 min"), several per
row below the cameras, instead of charts with their own time axes. Every panel
has an always-visible remove button, and an added item in the picker comes off
again with a click.

The Home Assistant picker lists the entities that appear on Home Assistant's
own dashboards and on HomeHub's HA board (50 of 625 on the real instance), by
friendly name, grouped by area, with "Show all entities" as an option.
`GET /ha/{id}/entities?used=true` reads the dashboards' configs and caches the
result for five minutes.

## 0.7.3 (branch `unifi-console`)

Scrubbing Protect's timeline is light again, above all zoomed out. Nothing
downloads while the timeline is dragged (each stop of a drag used to start a
fetch of the footage there, and Zimmer PH's 7680x2160 segments are 16 MB per
10 s); still frames of the footage under the playhead show instead, as
Protect's scrubbing previews do, on a coarser grid the further out the zoom;
and the player buffers 12 s ahead instead of 30.

## 0.7.2 (branch `unifi-console`)

Recorded playback shows the right time. HomeHub turned video time into clock
time by adding up Aperture's segment lengths, but those segments overlap by
about 60 ms each and hls.js lays the video out by the stream's own timestamps,
so the two drifted apart over the day: three minutes by the afternoon. The
time now comes from the segment actually playing, every seek is checked once
its footage has loaded, and Aperture's whole-second start (the first frame is
about a second older) is corrected. Measured against a clock in Zimmer PH's
picture: within a second at any time of day. The drift also made seeks near
the end of today's footage land past it, which stalled the player.

## 0.7.1 (branch `unifi-console`)

In the console a row click opens a side panel over the table, as UniFi OS
does, and never leaves the page. Devices, Workloads, Updates, Admins,
Integrations, Alarm Manager, Logs and Protect's cameras each have one, with
icon tabs (overview, statistics, activity, update runs) and the full page as a
single button inside it. The open panel is in the address (`?id=`), and
Escape closes it. The camera panel is read-only and links to the camera in
Aperture for settings.

## 0.7.0 (branch `unifi-console`)

A third look, **Console**: HomeHub as a UniFi OS console. An admin picks it in
Settings; Classic and Liquid Glass are unchanged.

- **Shell:** 56px header with the console name and an app switcher (Systems,
  Protect, Home), a 56px icon rail per app with the console's own pages at its
  foot (Settings, Logs, Alarm Manager, Integrations, Admins), UniFi's palette,
  radii and 37px table rows, measured from the owner's screenshots and from
  Aperture's hand-off.
- **Systems app:** Dashboard, Devices (every system), Workloads (containers and
  guests), Updates (HomeHub and PatchPilot fleets).
- **Console pages:** Settings with a UniFi settings nav, Logs (signals and
  audit), Alarm Manager, Integrations, Admins.
- **Protect app:** live wall, Detections, Cameras, Playback with the vertical
  scrubber, through a new read-only Aperture proxy for coverage, segments,
  events, HLS, frames, snapshots and thumbnails. Playback and detections need
  the media:read, coverage:read, segments:read and events:read scopes on
  HomeHub's Aperture token.
- **Timeline:** one scrubber drives camera playback, Home Assistant sensors,
  metrics and events side by side; the moment is shareable as a link.

## 0.6.4 (test branch `glass-app-test`)

The look switch reaches the public landing page too. In the classic look it is
the same board (greeting, figures, availability, attention, tiles) in the app's
flat design: its own surfaces and edges, each person's light or dark theme, no
picture behind and no frost. Liquid Glass is unchanged.

## 0.6.3 (test branch `glass-app-test`)

An admin picks the app's look for everyone in Settings: Liquid Glass (the
default, what 0.6.2 shows) or Classic, the flat look from before the glass
work with each person's own light or dark theme. The server stamps the look on
every page load, so the first paint is already in it; a change reloads the
admin's page and reaches everyone else on their next load. The classic look
never loads the glass stylesheet or the WebGL renderer.

## 0.6.2 (test branch `glass-app-test`)

A wallpaper behind the glass, served from the data dir at `/wallpaper`. Put any
WebP at `data/wallpaper.webp` and it shows on every page, with the refraction
bent from it. Without one, pages fall back to the painted dusk view. The image
stays out of the repository, which matters for a licensed picture: `origin` is
a public mirror. Browsers cache it for an hour.

## 0.6.1 (test branch `glass-app-test`)

The landing page's availability chart colours every hour: green when fully up,
amber for a dip, red for an outage, and an outline for an hour with no samples.
Bars run on a 0 to 100 % scale. On the old 90 to 100 % scale an 85 % hour sat
on the floor and read as a missing bar. The hour still running has a white
outline instead of being the only blue bar.

## 0.6.0 (test branch `glass-app-test`)

The UI is built on [Glisse](https://glisse.kelvinzhang.ca) 0.5.0 (MIT), Kelvin
Zhang's Liquid Glass for React.

- Cards, the sidebar, the top bar, dialogs and every landing pane are Glisse
  `Glass`, with its frost and its painted rim.
- Buttons are Glisse's: primary is filled, secondary is clear glass. Switches
  and sliders are Glisse's, with their refracting thumbs.
- Phones get a Glisse tab bar for Overview, Systems, Signals and Utilities.
- HomeHub's colours follow Glisse's palette: neutral glass, iOS blue and iOS
  green. Fields are pills, and corners are rounder.
- Menus, selects and popovers keep their Radix behaviour in Glisse's menu
  surface. Glisse's own Menu and Input have different APIs from the app's.

Glisse refracts each pane with a live SVG backdrop filter. In the test renderer
that scrolled at 3.8 fps, against 43.5 before. The panes therefore take their
bend from HomeHub's single WebGL pass, and scrolling measures 47.9 fps. Glisse's
switches, sliders, tab bar and dialogs keep their own refraction, as only a few
are ever on screen. Ghost buttons stay plain text: glass on every toolbar icon
would cost the same as the panes.

To go back to 0.5.7, see the `pre-glisse` tag.

## 0.5.7 (test branch `glass-app-test`)

Liquid glass rebuilt for speed, with the same look. A pixel comparison against
0.5.6 shows a mean difference of 0.6 out of 255, and 0.09 % of pixels visibly
different.

- Panels no longer use backdrop filters, which re-rendered every panel on every
  frame. One WebGL canvas draws the bends in a single pass, at one pixel per CSS
  pixel, and only when something moves. Idle costs nothing.
- The picture behind stays a plain background that never repaints.
- Scrolling a 2x page in the software renderer used for testing went from 7.3 fps
  with stalls up to 483 ms, to 47.7 fps with a worst frame of 50 ms.
- Refraction now also runs in Safari and Firefox, which have WebGL. Dialogs and
  menus still need Chromium for theirs.
- The canvas follows scrolling from the main thread, so a bend can trail its panel
  by a frame during a fast scroll.

## 0.5.6 (test branch `glass-app-test`)

Clean corners. The lens rounded its corners wider than the panel did, so the bit
of panel left over in each corner took the full bend at once and showed as a
small dark wedge. The bend now follows the panel's exact outline at the rim and
eases smoothly inward, on every shape from cards to pill-shaped bars.

## 0.5.5 (test branch `glass-app-test`)

Refraction rebalanced after 0.5.4 proved far too strong. The dome across a whole
panel drew a round lens inside every box. The bend is now a band along the edge,
up to 44 px wide and following the panel's outline, with a shift of up to about
55 px at the very rim. The middle of a panel stays straight.

## 0.5.4 (test branch `glass-app-test`)

- Much stronger refraction. The lens is now a thick dome across each panel's
  short side, with a shift of up to about 300 px at the very rim of the largest
  panels, instead of a bend that faded within a few pixels.
- Panels are clearer, with less tint and almost no blur.
- The top bar floats over the page, so content scrolls underneath it.
- The highlight that followed the pointer is gone. The rim light stays, static.

To go back to the weaker version, see the `pre-strong-refraction` tag.

## 0.5.3 (test branch `glass-app-test`)

Liquid glass, after Apple's material, on top of the 0.5.2 test.

- Real refraction: each panel gets a displacement map computed from its size and
  corner radius, using Snell's law over a squircle bevel. What sits behind a panel
  bends at its rim, and the middle stays straight and nearly clear.
- Slight colour dispersion at the rim, because each colour channel bends by a
  different amount.
- A lit rim and a soft sheen across the face. The selected nav item and primary
  buttons catch light too.
- Panels give a little when pressed, and spring back.
- Dialogs and menus use a heavier blur, so text behind them stays out of the way.

Refraction needs Chromium (Chrome, Edge, Brave), the only engine that takes an SVG
filter as a backdrop filter. Safari and Firefox keep blur with the same rim. At
most 36 panels are refracted at once, and only those on screen.

To go back to plain glass, see the `pre-liquid-glass` tag.

## 0.5.2 (test branch `glass-app-test`)

A test of the landing page's glass look across the whole app: the dusk view
behind every page, frosted panels and dialogs, floating sidebar and top bar, and
softer corners. The app is dark only on this branch, so the theme switch is gone
from the user menu and the palette. Stored theme choices are left alone.

To go back, see the `pre-glass-app` tag: `main` holds the app without this.

## 0.5.1

The landing page is redesigned after the Glassy Dashboard V5 reference: frosted
dark glass over a dusk mountain view, always dark whatever the app theme is.

- A greeting, then the summary line. Signed in, it uses your name.
- Big figure cards for the fleet and the top numbers.
- A 24-hour availability chart built from the stored uptime history. The newest
  hour is lit, and bad hours take a colour. Its scale runs from 90 to 100 %.
- A "Needs attention" list naming what is offline or degraded.
- Every tile as a glass card with a coloured icon and a small lift on hover,
  which stays still under "reduce motion". Click behaviour is unchanged.
- Signed in: quick links in the top bar, and a side rail on very wide screens.

The background is painted by `references/landing-dusk-paint.mjs` and weighs 36 KB.
The reference's photo is not used: the pack only holds low-resolution frames of
someone else's video. Edit mode keeps the plain app look, and the rest of the app
keeps its flat design. `/api/public/landing` is unchanged.

## 0.5.0

An SFTP browser under Utilities, at `/tools/sftp`. No database migration.

- Connect with a saved SSH host in one click, or type in a server with a password
  or private key. Several connections stay open as tabs, and a page reload keeps
  them.
- Split view: each pane shows any open connection, so it can be two folders on
  one server or one folder each on two servers.
- Drag from your computer into a pane or onto a folder, folders included. Drag
  between panes and into folders. Within one connection a drag moves (Ctrl
  copies); across connections it copies (Shift moves). Transfers between servers
  run on HomeHub, so closing the tab does not stop them.
- Drag to your desktop in Chromium browsers. A file arrives as itself, and a
  folder or a selection as a zip. Firefox and Safari do not support this, so use
  Download there.
- Multi-select with Ctrl, Shift and the keyboard, a context menu, rename, new
  file and folder, permissions with recursive apply, a text editor, image
  preview, filter, hidden files, sortable columns, back and forward, an editable
  path, and a transfer queue with progress and cancel. F2 renames, F5 copies, F6
  moves, F7 makes a folder, Del deletes.
- Downloads resume, because range requests work. Folders stream as a zip with
  nothing held on HomeHub's disk.

Safety:

- A saved host needs the same right as a terminal on it. A manual connection
  needs shell on all SSH hosts. The right is checked on every call, so taking a
  grant away ends the session at its next call.
- Manual credentials are used to log in and never stored. Manual connections
  cannot reach loopback or link-local addresses. Host keys use the same pinning
  as terminals, and a changed key is refused.
- Sessions belong to the user who opened them, and close after 30 idle minutes.
  Connect, read, write, rename, chmod, delete and transfer actions are audited.
- Uploads and saves go to a temporary name and move into place when complete, so
  a dropped connection never leaves half a file over a good one. A replaced file
  keeps its mode.
- Deletes and copies never follow a link, so a link to `/` costs one link. The
  filesystem root is refused. The editor refuses to save over a file that changed
  since it was opened. Nothing is replaced without asking.

Checked: the engine against a real SSH server in-process, and against OpenSSH's
own `sftp-server`. The routes end to end through the real router and a database,
including permissions, a 16 MiB upload, range requests and revoked grants. The
page in a stubbed browser at phone and desktop width with simulated drags.

Not checked: a live server, and a real drag from an operating system's file
manager. Browsers cannot script that, so the walk feeds the same drop event by
hand.

Not in this build: a pane for the local disk, because browsers only offer that
on Chromium over HTTPS. Bookmarks, sync and search are also left out, and owners
show as numeric IDs because SFTP does not send names.

## 0.4.0

Ten new read-only system types, each with a Test button, a module page in both
languages, an Overview card, a nav and command palette entry, and a landing
tile: Proxmox Backup Server, PostgreSQL, Unraid, Forgejo, Prometheus (with
Alertmanager), Grafana, Uptime Kuma, ntfy, Pocket ID and Cloudflare Tunnel.

No database migration. Nothing is connected until you add the instances under
Systems. This build creates no tokens, users or instances.

- Nothing here can change an upstream system. The drivers share a client with
  GET and one POST, used only for Unraid's GraphQL queries, and a test fails on
  any other call. PostgreSQL sessions open with
  `default_transaction_read_only=on`, so the server refuses a write too. There
  is no query box.
- Redirects are not followed, because Go would forward a custom key header to
  the new host. The Test button names the address to use instead.
- `/api/public/landing` carries counts, percentages and rates only for these
  types, never a name. Pocket ID adds no figures.
- Grants work per child: `pbs/<id>/datastore/<name>`,
  `postgresql/<id>/database/<name>`, `unraid/<id>/disk/<name>` and `/share/`,
  `forgejo/<id>/repo/<owner>/<name>`, `prometheus/<id>/job/<name>`,
  `grafana/<id>/dashboard/<uid>`, `uptimekuma/<id>/monitor/<id>`. Anything that
  spans children (PBS tasks, rule groups, data sources) needs view on the whole
  instance.
- Readings are cached 10 to 120 seconds per type, so health, metrics and open
  pages share one round of upstream calls, bounded by `upstreamCallTime`.
- Unraid field names come from `api/generated-schema.graphql` at `v4.37.5`. The
  schema is vendored under `testdata`, and a test checks every queried field
  against it.

Where the build differs from the spec:

- A system that answers its health call but refuses the data calls (a revoked
  token, an unreachable configured Alertmanager) is `degraded` with the reason.
  The spec lists no such case, and `connected` would be untrue.
- Signals use the existing status collector, which already raises a warning for
  any degraded instance with its message, after the dwell time. A collector per
  type would have sent the same fault twice.
- Without Alertmanager, firing alerts come from the Prometheus rules. With it,
  silenced and inhibited alerts are left out.
- Grafana answers 503 when its database fails, which counts as degraded.
- Forgejo and Grafana rows link through the Service URL only, so they have no
  link until it is set.
- `/ready` answers 503 at zero connections; cloudflared reads the body and calls
  that degraded.

Checked: every driver against recorded fixtures, including each degraded rule.
Uptime Kuma, ntfy, Pocket ID with its gate, and both tunnel connectors against
the live services. PostgreSQL against a throwaway PostgreSQL 17 server. Every
module in a stubbed browser at phone and desktop width in both languages.

Not checked live, for lack of credentials or reach: Proxmox Backup Server,
Unraid, Forgejo's token calls, Grafana's token calls, Prometheus and
Alertmanager. Their fixtures follow the published APIs, so expect the first real
Test to be the proof.

## 0.3.0

Upgrading applies database migrations 00044 and up on first start.

### PatchPilot safety

- Each run checks the cluster first (running vzdump, quorum, replication
  failures, open critical signals, unresolved failed hosts) and skips with the
  reason recorded. The Proxmox checks repeat before each host.
- Linked guests get a `pre_patch` snapshot without RAM state before patching.
  Only that snapshot name is ever touched, and it stays until the next good run
  replaces it. If it cannot be taken, the host fails without patching.
- After patching: wait for the new boot ID if it rebooted, then a health check
  of SSH, new failed units, the health URL and the health port.
- A failed health check raises a critical signal with the rollback time and a
  link to the host. Stop on failure is on by default. Nothing rolls back
  automatically: the host run offers **Roll back** and **Keep current state**.
- The host HomeHub runs on goes last, never auto-reboots, and its run result
  survives a PostgreSQL restart.

Where the build differs from the spec:

- A failure with no snapshot does not block later runs. "Unresolved failures
  block" plus "no snapshot shows neither button" would lock such a host out for
  good. It still raises the critical signal, and the next run re-tests it.
- Any failure after patching started counts as a failed health state, including
  a package manager error. Failures before patching touch nothing, stay a
  warning and need no decision, but still count for stop on failure.
- Manual runs get the same pre-flight (409 `preflight_blocked`) and stop on
  failure.
- Cluster checks cover the clusters of the run's linked hosts, plus every
  enabled Proxmox integration when the run includes an unlinked Proxmox node.
- Anything that cannot be checked counts as a block.
- A cluster check tripping mid-run stops the rest of the run, whatever stop on
  failure says.
- Linking a guest also needs `control` on that Proxmox guest.
- `is_self` is a switch in host edit, with no auto-detection.
- The signal stays open while the run is unresolved, even after later clean
  runs of other hosts.
- New columns beyond the spec: `snapshot_at`, `baseline_units`,
  `rollback_detail`. New host status `rolled_back`.
- Fixed along the way: any vault read error generated a new fleet SSH key, so a
  database blip could have locked out the fleet. Only a true not-found does now.

Live results on the two-node ZFS cluster (`TestLiveRollback`, throwaway LXC 9901,
removed afterwards, `TestLiveLeftovers` confirms nothing remains):

- A running vzdump shows in `/cluster/tasks` with an empty status and no end time,
  and is detected.
- `fail_count` is present in `/nodes/{node}/replication`, and `snaptime` matches
  the snapshot taken.
- Rollback of a replicated guest works after replication has run past `pre_patch`.
  The guest ends stopped with its snapshot config restored. Replication carries on
  with no failures and needed no manual repair.
- Rollback is refused by Proxmox if a newer snapshot exists ("not most recent
  snapshot"). A manual snapshot taken after `pre_patch` therefore blocks it until
  that snapshot is removed. It shows as a failed rollback and the buttons stay.
- HA-managed guest: snapshot delete, create and rollback all work. HA starts the
  guest about 10 seconds after the rollback, and it stays in the started state.
- A guest's `description` is not part of a Proxmox snapshot, and the cluster summary
  lags live status by seconds, so the code reads live guest status.

Not covered live: a full PatchPilot run with a forced health failure, delivery of
the critical signal to real channels, and the boot ID change on an LXC reboot.
These are covered by simulator tests only.

**Upgrade note:** the repo's unit now uses `Wants=postgresql.service`, not
`Requires=`. With `Requires=` a PostgreSQL restart also restarts HomeHub, which
would end a run on the `is_self` host. Install it with `make install-service`
before enabling `is_self`.

### Sign-in with OIDC

- Generic OIDC with PKCE S256, state and nonce, from a new card in app settings.
  OIDC never creates an account. Identities link by verified email, once, or
  through **Connect sign-in** on the Account page.
- Password and passkey sign-in stay as the fallback. `next` is honoured after
  every kind of sign-in.

Where the build differs from the spec:

- `next` is held server side against `state`, not encoded in it.
- Connect starts with an authenticated `POST /auth/oidc/connect`, so another
  site cannot start a link on a signed-in browser.
- New public `GET /auth/oidc/config` gives the login page the label and start
  URL, which is absolute on `app_url`.
- `user_identities` has a surrogate `id` for disconnect.
- An empty client secret is allowed, for public PKCE clients.
- Disconnect counts another identity as a way in only if it is from the
  currently configured, enabled issuer.
- `/start` while already signed in redirects to `next`.
- A user already linked at an issuer is not linked to a second subject by email.

### Landing page

- `/` is now a page of tiles for everyone, and the Overview moved to `/overview`.
  Connected systems appear on their own; custom tiles and Caddy sites can be
  added in edit mode. The layout is one shared page, saved with **Done**.
- Systems gain an optional **Service URL**, used exactly as typed by every Open
  System button and tile. It never triggers the stored-secret re-entry rule.
- `GET /api/public/landing` is the one new unauthenticated data endpoint. It
  answers from an allow-list, so hidden tiles, config and secrets are not in it.

- After the first deploy the page became a dashboard, at the owner's request. A
  summary names what is down and adds up the main figures; each tile shows live
  numbers from the stored metrics (CPU, RAM, guests, containers, players, DNS
  queries and so on), its state in words, and a thin 24-hour uptime strip. One
  uptime sample a minute goes into `landing_uptime` (migration 00047), kept for 8
  days. This replaces the spec's "no stats, up, down or unknown only". HomeHub's
  address resolves only on the LAN, so these figures are not on the internet. If
  that ever changes, `/api/public/landing` shows them to anyone who can reach it.

Where the build differs from the spec:

- The public service URL is only `web_url`, never derived from a system's
  config, which would publish internal addresses. So a signed-out click on a
  system with no Service URL goes to `/login?next=<module>`. Set a Service URL
  on a system to give signed-out visitors a direct link.
- Public tiles carry one extra field, `key`, because `/dns` has no instance id
  and a tile needs a stable identity.
- Module permission is judged by whether the system appears in `/integrations`,
  the server's own visibility check, which also respects view-as.
- Signed in, no permission and no Service URL: the tile is dimmed and does not
  navigate.
- Icons are a curated list of 98 lucide names, stored by name, so the page does
  not carry the whole icon set.
- A probe blocked by the egress guard reports unknown, not down. Degraded systems
  count as up. Hidden tiles are not probed.
- The page is also served to an account that must change its password.
- Dividers and groups carry an `id`. Caddy tiles store their URL like custom tiles.
- There is no app name setting, so the name is always HomeHub.
- Service URLs are capped at 2048 characters.

### Design system

- New tokens, primitives, shell, page header and chart styling, with a restrained
  blue accent, flat bordered panels and a dense 4px grid. `npm run check:style`
  fails on gradients, blur, ping, hover scaling and stray `rounded-full` in CI.
- Every page and component is redrawn in it: lists are tables, every page has one
  header, status colour means status only, and data views use the full width.
- All wording was rewritten in English and German: 4216 strings with the same keys
  and placeholders in both. `npm run check:locale` fails CI on em dashes,
  exclamation marks, mismatched placeholders, or anything over 120 characters
  outside the assistant setup guides. Utilities that had hard-coded English are
  now translated.
- Times and dates follow the UI language rather than the browser.

Where the build differs from the spec:

- Home Assistant dashboard and entity cards stay cards, because they carry inline
  controls that a table would drop.
- Detail pages inside a module (container, guest, instance) use a compact back
  row rather than a second page header, because the module header carries the tabs.
- The Minecraft inventory keeps its game look, including the enchantment glint.
  Consoles for AMP and Minecraft keep their fixed dark palette; the database
  console now follows the theme.
- Calendar colours are small squares, because round dots are reserved for status.
- Small non-visual fixes came with the work: a dialog that always showed the same
  chart title now names the pool, a status label that showed raw values reads
  properly, and the database landing no longer links to pages that would answer
  403.

## 0.2.0 — security and reliability pass

A full audit of HomeHub, with every confirmed finding fixed. Upgrading
applies database migrations 00040–00043 on first start.

### Security

- **Shells need configure.** Terminals, container exec, VM consoles, guest
  SSH, the SQL console and the assistant's SSH commands now need configure on
  the resource instead of control, so the built-in Operator role no longer
  gets root on every system. Dropping or emptying a table needs delete.
  **Upgrade note:** custom roles that relied on control for shells need
  configure on those resources.
- **No borrowing SSH keys.** Binding a resource or an integration to a
  registry SSH host needs the shell right on that host.
- **Stored secrets stay with their destination.** Changing the address, port,
  TLS setting or login of an integration, backup target, notification channel,
  inline SSH credential or password SSH host requires re-entering its secret.
- **Nobody grants more than they hold.** Assigning roles, writing grants,
  editing or deleting roles, and resetting, revoking or deleting users all
  require the caller to hold every right involved.
- **Calendars have permissions** (`calendar/<id>`: view, control, configure,
  delete) instead of only requiring a session; repeat rules more frequent than
  hourly are refused and expansion is bounded.
- **Database browser:** the server's own schemas (password hashes) are no
  longer reachable through it; the live query list needs control; the
  create-table builder escapes backslashes (SQL injection); passwords are
  redacted from SQL console audit entries; MySQL uses TLS when offered.
- **Caddy:** site fields are validated so they cannot inject directives into
  the Caddyfile, and editing sites needs configure.
- **Assistant:** the SSH command classifier is shell-aware and fails closed
  (substitutions, redirects, acting flags of find/sort/env/ip…, interpreters);
  every command it runs is audited; unlocking, opening, disarming and taking
  systems down wait for a confirmation; answers no longer load remote images.
- **Telegram:** the bot token never appears in errors or status; proposals
  carry a code and a yes only runs the proposal it answers; link previews are
  off; the bridge retries instead of stopping after one failed start.
- **Sign-in:** the setup wizard needs a one-time token from the server log or
  `<data dir>/setup-token`, and only one first Owner can be created; failed
  logins lock only the attacking address, not the account; passkeys require a
  PIN or biometric (**upgrade note:** keys without a PIN stop working until one
  is set); recovery codes carry 80 bits and are stored salted; sessions have a
  90-day hard cap and signing out closes open terminals; invites redeem
  atomically; password hashing is concurrency-limited.
- **HTTP:** the client IP behind trusted proxies is taken from the right of
  X-Forwarded-For; a Content-Security-Policy on every response and HSTS over
  HTTPS; converter uploads up to the promised 1 GiB get through.
- **Backups and keys:** the backup key is only created when genuinely absent,
  never replaced on a read error; a restore is all-or-nothing, refuses
  archives from a newer HomeHub and is never retried; backups now include
  uploaded workspace files; NFS/SMB/S3 paths cannot escape the backup folder;
  a missing `master.key` stops startup instead of being regenerated when
  secrets exist; new secrets are bound to the record they belong to
  (**upgrade note:** a binary older than 0.2.0 cannot read secrets saved by
  0.2.0); an SSH host key is refused when its pin cannot be read.

- **Converter sandbox without root.** Media conversions (ffmpeg, ImageMagick,
  libraw, pandoc) used to run unsandboxed whenever HomeHub was not root,
  including in the Docker image. They now run in user, mount, network and PID
  namespaces on a private read-only root that does not contain the data
  directory or `master.key`, with every capability dropped. Where no sandbox
  is available, media conversions are refused unless
  `HOMEHUB_CONVERT_UNSANDBOXED=1` is set.
- **Network tools cannot reach HomeHub's own host.** The SSL check, TCP/port
  check, IP scanner, ping, DNS-against-a-server and Wake-on-LAN now share the
  HTTP tester's egress guard: loopback, link-local, cloud-metadata and
  `0.0.0.0/8` addresses are refused at connect time; LAN addresses stay
  reachable.
- **Minecraft pairing codes cannot be brute-forced.** Wrong codes are limited
  per IP and globally, and each live code is withdrawn after 10 wrong guesses.
- **Minecraft skin proxy** now requires a session, accepts only real player
  uuids, and its cache is bounded (512 entries, one hour).
- **LIKE wildcards in names are escaped.** Deleting a folder named `%` deleted
  every nested file you owned; all pattern queries now match literally.
- **Workspace quota** (2 GiB per user) is enforced on every write: new and
  edited text files, and parallel uploads, not just a single upload.
- **Audit log is append-only at the database.** A trigger refuses updates
  and deletes except retention pruning.
- **Setup snippets prefer HTTPS.** Minecraft pairing and the caddy-reader
  installer use the configured https external URL when the page is open over
  plain http, and the installer verifies the binary's SHA-256 before running it.

### Reliability

- Startup now actually waits for PostgreSQL (up to a minute) instead of failing
  on the first refused connection.
- Background jobs interrupted by a restart are marked failed ("interrupted by
  restart") instead of staying "running" forever. Jobs for the same target no
  longer pile up (backups, dumps, container actions, schedules), and every job
  has a time limit (one hour by default).
- One slow browser tab can no longer stall live updates for everyone.
- The audit log and PatchPilot run history are pruned nightly (defaults: 365
  and 90 days, configurable in *Settings → History retention*).
- Metric rollups and retention use new time indexes instead of scanning the
  whole sample table every five minutes.

### Operations

- `make deploy` refuses to restart into a binary other than the one it just
  built and verifies the running process afterwards; recipes fail on any
  failing command, including inside pipelines.
- The systemd unit in `deploy/` gains hardening compatible with what HomeHub
  does (NoNewPrivileges, PrivateTmp, ProtectSystem=full and related settings),
  and `make install-service` writes it with this checkout's paths.
- The Dockerfile now matches `make build`: the Go version from `go.mod`, the
  Gradle wrapper, the embedded caddy-reader helper, the VERSION stamp, and the
  runtime tools the app runs (pg_dump 17, ffmpeg, ImageMagick, libraw, pandoc).
- `homehub migrate` applies the schema without starting the server.
- Continuous integration runs go vet, go test (with a PostgreSQL service for the
  database-backed tests), and the web typecheck and build.

## 0.1.0

First public release.

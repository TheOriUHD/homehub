# The console look

HomeHub as a UniFi OS console. An admin picks it in Settings → Look ("Console");
the server stamps `data-look="console"` on `<html>`, `lib/look.ts` exports
`CONSOLE`, and `main.tsx` loads `console/console.css`. Classic and Liquid Glass
are untouched.

The owner's brief, in their words: clone the details, not the general idea.
Corner radii, padding, density, colours. Condensed equals professional.

## Sources of truth

1. **The owner's UniFi screenshots**: `/opt/homehub/data/unifi-refs/<n>.webp`
   (gitignored: they show real names and addresses; never copy them into git).
   They are **1:1 CSS pixels** (2000×1299). Measure with PIL:
   `python3 -c "from PIL import Image; im=Image.open('4.webp').convert('RGB'); print(im.getpixel((x,y)))"`.
   Index:
   - Network: 1 site manager, 2 dashboard, 3 topology, 4 devices, 5 clients,
     6 ports (Time Machine scrubber), 7 radios, 8 flows,
     9–10 settings overview, 11 port forwarding/profiles, 12–13 WiFi,
     14–15 networks, 16 internet, 17 VPN, 18 CyberSecure, 19 high availability,
     20 policy table, 21–22 zones, 23 objects, 24 routing, 25 system,
     26 updates, 27–28 management general, 29 storage, 30 push notifications,
     31 logs, 32 integrations, 33 alarm manager, 34 admins.
   - Protect: 35 dashboard (live wall), 36 detections, 37 devices, 38 playback,
     39 case manager, 40 settings general, 41 intelligence, 42 evidence trust,
     43 recording & storage, 44 off-site archiving, 45 system log,
     46 alarm manager, 47 integrations, 48 admins.
   - Side panels (a row click opens a panel over the right of the table; the
     page never changes): 49 admin account tab, 50 admin activity tab,
     51 Protect camera overview tab, 52 camera settings tab, 53 Network device.
2. **Aperture's hand-off** (a UniFi Protect clone the owner already approved):
   `/tmp/claude-0/-root-homehub/5b6d12b4-32e4-4b65-846a-2ef633d46f72/scratchpad/aperture-ui/DESIGN.md`
   and its source next to it in `aperture-ui/src`. Section 2 has every token,
   section 3 every component, section 4 the playback timeline, section 5 the
   Aperture API and 5.7 what HomeHub must never do.

Where the two disagree, the screenshots win. Measured so far: header 56px
(Aperture had 48), rail 56px, rail items 36px on a 48px pitch, table rows 37px
pitch (36px + 1px rule), filter sidebar ~306px, settings nav ~243px.

## Palette (dark only; no light mode until the owner sends light screenshots)

Tailwind classes from `app.css` @theme: `bg-ink-950/900/850/800/750/700/650/600`,
`border-line`, `border-line-strong`, `text-fg`, `text-fg-muted`, `text-fg-faint`,
`text-brand`, `bg-brand-solid`, `bg-brand-ink`, `bg-online`, `bg-warn`,
`bg-danger`, `bg-rec`, `bg-rail-idle/rec/event`, `shadow-pop`, `shadow-drawer`.
HomeHub's semantic tokens (`bg-surface`, `text-fg-muted`, `border-edge`, …)
point at the same palette in the console, so classic pages fit in.

Page `#111314`, header and active items `#282a2e`, filled panels `#1b1e21`,
hairlines `#222527`, control borders `#2f3236`, text `#f2f4f5` / `#a5a8ac` /
`#6f7378`, table body `fg/80`, accent `#4797ff`, filled buttons `#006fff`,
selected row and active rail `#022650`, green `#39c66d`, amber `#eb9608`,
red `#f2565b`. Radii: 6 controls, 8 panels/cards/menus/dialogs, 4 pills/tags,
0 live video tiles. Font Inter 14px base, 13px table/section headers in
filters, 12px hints. Never `rounded-xl`.

## Building blocks

- `console.css`: `u-btn-primary|outline|ghost|subtle|danger`, `u-btn-icon`,
  `u-link`, `u-panel`, `u-frame`, `u-card`, `u-pill(-blue|green|orange|red)`,
  `u-tag`, `u-input`, `u-label`, `u-hint`, `u-seg` + `u-seg-item`, `u-tabs`,
  `u-tbl` (+ `u-tbl-hover`, `tr.is-selected`, `tr.is-faded`, `td.u-num`),
  `u-nav-item`, `u-side-item(.is-active)`, `u-osd-chip`, `u-osd-btn`,
  `u-osd-stamp`, `u-rec-pulse`. They live in the `components` layer, so a
  Tailwind utility on the same element still wins.
- `ui.tsx`: `SidebarPage`, `PageBody`, `SearchField`, `SidebarSection`,
  `SidebarBlock`, `SidebarLinks`, `CheckRow`, `RadioRow`, `Segmented`,
  `TabBar`, `RangeSeg` + `RANGE_MS`, `Table`, `EmptyRow`, `SidePanel`,
  `DetailSection`, `InfoList`, `Section`, `LinkBar`, `Notice`, `SettingsRow`,
  `SettingsHeading`, `StatusDot` + `statusTone`, `SeverityBars`, `Pill`, `Tag`,
  `Initials`, `Toggle`, `Empty`, `compactCount`, `useDesktop`.
- `apps.ts`: which app owns which address and what each rail shows.
- `shell.tsx`: header, app switcher, rail, mobile bar. Pages listed in its
  `BARE` set lay themselves out edge to edge; every other page gets 16/20px
  padding.

## Rules

- A row click opens a `SidePanel` (440px, from the right, over the table, the
  row stays selected with `is-selected`) with icon tabs; it never navigates
  away. A full page is one button inside the panel ("Open", like UniFi's
  "AirView"). This is the owner's explicit rule.

- Strings: each area keeps its own `src/locales/console/<area>.en.json` and
  `<area>.de.json` (they load under `console.<area>`). English and German in
  parity, no em dashes, no "!", 120 characters max (`npm run check:locale`).
- No stub data, no dead controls. If HomeHub has nothing behind a UniFi
  control, leave the control out.
- Every page keeps HomeHub's permission checks (`useAuth().can`).
- `src/console/**` may use `rounded-full` and `backdrop-blur` (UniFi draws
  round dots and blurred chips over video); the rest of `src` may not.

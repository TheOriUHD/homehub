# HomeHub live protocols

Scope: (a) the multiplexed live WebSocket `/api/ws`, (b) the Aperture live-video WebSocket, (c) the Docker container-log WebSocket.
Every claim cites `file:line` (paths relative to `/opt/homehub`). Where the code leaves something open, it says **ambiguous**.
`api/openapi.yaml` was being edited in the working tree while this was written, so its schemas are cited **by name**, not by line.

---

## (a) `/api/ws` — the multiplexed live socket

### a.1 Connecting and authenticating

- **URL:** `GET /api/ws`, upgraded to a WebSocket (`internal/httpserver/server.go:79`). The web client uses `ws(s)://<host>/api/ws` (`web/src/lib/ws.ts:26-27`).
- **Middleware order on `/api`:** `withHTTPContext`, `jsonBodyLimit`, `sessionMiddleware`, `originGuard` (`server.go:74-77`).
- **Credentials** (`sessionMiddleware`, `server.go:198-257`):
  - Cookie `homehub_session` is read first (`server.go:215-217`; name at `internal/api/server.go:46`).
  - Only if there is no cookie: `Authorization: Bearer <device token>`. The `Bearer ` prefix is case-insensitive and the value is trimmed (`server.go:218-222`).
  - Both resolve to a session row through `Auth.ValidateSession` (`server.go:224`).
  - An invalid token is not rejected by the middleware itself. The request goes on with no identity (`server.go:239-241`), and `wsHandler` then answers **HTTP 401** `{"error":"unauthorized",...}` (`server.go:325-329`).
  - A user with `MustChangePassword` gets **HTTP 403** `password_change_required` on every path except a short allowlist, and `/api/ws` is not on it (`server.go:202-211`, `234-238`).
  - The device-token contract (from the `createDeviceToken` description, mirrored in `web/src/lib/schema.d.ts:445`): send it on every request, the `/api/ws` upgrade included. It expires after 180 days unused and is revoked like any session.
- **Origin:** `originGuard` skips GET (`server.go:263-266`), so it does not apply to the upgrade. `websocket.Accept` then checks `OriginPatterns = [r.Host, AppURL host]` (`server.go:330-336`).
  - coder/websocket accepts a request **with no `Origin` header**. A native client should either omit `Origin` or send the HomeHub host. This is the library's behaviour, not something in this repo (reported from `coder/websocket@v1.8.15/accept.go:228-260` in the module cache).
  - A mismatched Origin gets HTTP 403 from the library.
- **View-as role:** the socket carries `id.ViewAsRole` from the session (`server.go:342`), and every permission check uses it (`internal/ws/hub.go:118`, `310`).
- **Binding to the session** (`bindToSession`, `server.go:404-437`):
  - Logout or revocation through the auth service closes the socket **at once** with close code **1008 "signed out"** (`server.go:411-415`).
  - Other ends (session expired, user disabled) are noticed within **30 s** and close the same way (`server.go:400`, `419-429`).
- **Normal close:** when the hub's loops end, the server closes with **1000 "bye"** (`server.go:343`).
- **Slow consumer:** each client has a 256-frame send buffer (`hub.go:62`). When it is full, the server closes with **1008 "client too slow"** (`hub.go:245-269`). Reconnect and resubscribe.
- **Inbound size:** `wsHandler` does not call `SetReadLimit`, so coder/websocket's default read limit applies (32 KiB in that library, **not verified in-repo**). Control frames are tiny, so this does not matter in practice.

### a.2 Frames

All application frames are **JSON text frames** (`hub.go:3-9`, `281`). The envelope struct is `frame{type, topic?, data?, message?}` (`hub.go:77-82`). Empty fields are omitted (`omitempty`).

**Client → server** (`hub.go:297-327`):

```json
{"type":"subscribe","topic":"<topic>"}
{"type":"unsubscribe","topic":"<topic>"}
```

- A frame that does not parse, or has an empty `topic`, is **silently ignored** (`hub.go:304-306`).
- Any other `type` is ignored too (the `switch` at `hub.go:307-325` has no default).
- There is no application-level ping message.

**Server → client:**

| frame | when | source |
|---|---|---|
| `{"type":"subscribed","topic":T}` | subscribe authorized | `hub.go:316-319` |
| `{"type":"error","topic":T,"message":"not authorized for this topic"}` | subscribe denied (including unknown topics) | `hub.go:309-314` |
| `{"type":"unsubscribed","topic":T}` | always, even if not subscribed | `hub.go:320-324` |
| `{"type":"event","topic":T,"data":<payload>}` | a publish | `hub.go:114`, `149`, `188`, `200` |

- `data` is omitted when the payload marshals to nothing. Several publishers pass `nil` as the inner `data` of an integration event, and that **does** appear as `"data":null` inside the payload (see a.4).
- The hub comment reserves binary frames for terminal subchannels (`hub.go:13-14`), but **the hub never sends binary** (`writePump` always writes `MessageText`, `hub.go:281`). Ignore binary frames.
- Subscriptions are **per connection** and are lost on reconnect. The web client resubscribes every topic on `onopen` (`web/src/lib/ws.ts:30-35`). It backs off 1 s, doubling to 30 s (`ws.ts:48-53`).
- There is **no snapshot on subscribe**. Events are deltas or "refetch" nudges, so fetch the REST state after `subscribed`.

### a.3 Keepalive

- The server sends a WebSocket **ping control frame every 30 s** and gives up if the pong does not arrive within 10 s (`hub.go:273`, `286-292`). URLSessionWebSocketTask answers pings automatically.
- Each outbound write has a 10 s timeout (`hub.go:280`).
- The client does not need to ping. If it wants to, any JSON or ping frame is harmless.

### a.4 Authorization per topic

Checked at subscribe time (`hub.go:309-311`). The rules are in `authorizeTopic` (`internal/app/app.go:465-505`), and **unknown topics are denied** (`app.go:502-503`).

| topic | rule | cite |
|---|---|---|
| `notifications` | any signed-in user | `app.go:470-472` |
| `agent` | any signed-in user | `app.go:473-476` |
| `calendar` | any signed-in user | `app.go:477-481` |
| `convert`, `grab` | any signed-in user | `app.go:482-484`; `GrabTopic = "grab"` at `internal/api/api_grab.go:33` |
| `signals` | signed in, **and** the signals surface is not hidden for this user | `app.go:485-490` |
| `health` | `view` on the health resource | `app.go:491-493` |
| `integrations` | `configure` on the integrations resource (admin) | `app.go:494-497` |
| `integration:<type>/<uuid>` and `metrics:<type>/<uuid>` | `VisibleUnder(<type>/<uuid>)`, i.e. the user can see that instance or anything under it | `app.go:498-501` |

How fanout re-checks permissions:

- **`Publish`** re-runs `authorize` for every subscriber on every event (`hub.go:116-124`). A revoked grant stops the stream within the RBAC cache TTL.
- **`PublishUser`** goes only to that user's connections that subscribed to the topic. It does **no** re-check at fanout (`hub.go:193-204`).
- **`PublishScoped`** delivers only to subscribers with `view` on a finer resource (`hub.go:137-157`). It does **not** re-run the coarse topic check.
- **`PublishRows`** filters a row list per subscriber by `view` on each row's resource, and skips a subscriber that sees no rows (`hub.go:166-191`).

### a.5 Topics and payloads (the `data` of `type:"event"`)

The topic list comes from every `Publish`, `PublishUser`, `PublishScoped` and `PublishRows` call in `internal/` (non-test).

#### `notifications` — per user (`PublishUser`)

`internal/notify/notify.go:78-81`; types from `internal/store/notifications.go:10-20`.

```json
{"id": 123, "ts": "2026-12-05T10:00:00Z", "severity": "error", "title": "...", "body": "...",
 "resource": "proxmox/<uuid>", "eventType": "integration.unreachable", "read": false}
```

- `id`: int64.
- `ts`: RFC 3339 time (Go `time.Time`).
- `read`: always `false`.
- The shape equals the OpenAPI `Notification` schema. Its `severity` enum is `info|success|warning|error`.

#### `agent` — per user (`PublishUser`)

`internal/api/selfcall.go:83-91`; topic constant `internal/api/api_calendar.go:40`.

```json
{"event":"changed","method":"POST","path":"/api/..."}
```

- Sent when the assistant, acting as this user, makes a successful (status < 400) POST, PUT, PATCH or DELETE (`selfcall.go:97-108`).
- It means "refetch what you show".
- `path` is the path the assistant called. The self-call router is the generated router built without the `/api` mount (`selfcall.go:21-26`, `36`), so the path is **probably** in OpenAPI form without `/api`, for example `/calendar/events/...`.
  - **Ambiguous:** this depends on what the assistant tools pass in, and the callers were not traced.
  - Treat `path` as informational only.

#### `calendar` — global (`Publish`)

`{"event":"changed"}`

- Sent after a calendar write through the API (`internal/api/api_calendar.go:44-48`).
- Also sent after every upstream sync job (`internal/app/app.go:384`).

#### `signals` — global (`Publish`)

Two shapes are published:

- `{"event":"changed","counts":{"<severity>":<int>,...}}`, from a sweep or `Emit` that changed something (`internal/signals/service.go:301-308`).
  - The counts map holds live, undismissed signals per severity (`internal/store/signals.go:235-252`).
  - Severities are `info|warning|critical|recovered` (`signals/service.go:18-21`).
  - A severity with zero signals is **absent** from the map, not 0.
- `{"event":"changed"}` with **no counts**, after a dismiss (`internal/api/api_signals.go:90`). Refetch the counts.

#### `convert` — per user (`PublishUser`)

`internal/convert/service.go:339-344`.

```json
{"event":"batch","batchId":"<uuid>","status":"running|done|partial|failed"}
```

- `running` comes from `service.go:194`, `232`, `248` and `283`.
- The final status comes from `finalStatus` (`service.go:223`, `286-307`).

#### `grab` — per user (`PublishUser`)

`internal/grab/service.go:282-286`.

```json
{"event":"grab","grabId":"<uuid>","status":"running|failed|done"}
```

The call sites are `grab/service.go:301`, `314`, `324`, `327` and `359`.

#### `integrations` — admin (`Publish`)

`internal/integration/manager.go:409-417`. Sent on every integration status change (`manager.go:388-407`).

```json
{"id":"<uuid>","type":"proxmox","name":"pve1","status":"connected","message":""}
```

`status` is one of `pending|connecting|connected|degraded|unreachable|disabled` (`internal/integration/integration.go:23-28`).

#### `metrics:<type>/<uuid>` — instance metrics (`PublishRows`)

`internal/integration/manager.go:371-383`. Sent after each collection tick.

```json
{"samples":[{"resource":"proxmox/<uuid>/guest/101","metric":"cpu","ts":1764930000000,"value":0.42}, ...]}
```

- `ts` is unix **milliseconds** (`manager.go:378`).
- The sample's `Unit` is **not** sent (`internal/metrics/metrics.go:17-23` vs `manager.go:375-380`).
- Each subscriber gets only the rows it may view.

#### `integration:<type>/<uuid>` — instance events

Generic wrapper: every integration publish wraps its payload as

```json
{"event":"<event name>","data":<event payload or null>}
```

- `Deps.Publish` does this at `internal/integration/manager.go:241-245`.
- `Deps.PublishScoped` does it at `manager.go:246-251`.
- Minecraft wraps at `internal/app/app.go:201-206`, and PatchPilot at `app.go:227-230`.
- `<type>/<uuid>` is `Instance.ResourcePath()` (`internal/integration/integration.go:40`).

Known events by integration type:

| type | event | `data` | scope | cite |
|---|---|---|---|---|
| `docker` | `containers-changed` | `null` | Publish | `internal/integrations/docker/conn.go:157` |
| `tailscale` | `devices-changed` | `null` | Publish | `internal/integrations/tailscale/conn.go:141` |
| `caddy` | `sites-changed` | `null` | Publish | `internal/integrations/caddy/conn.go:232` |
| `proxmox` | `guests-changed` | `null` | Publish | `internal/integrations/proxmox/proxmox.go:282` |
| `proxmox` | `tasks-changed` | `null` | Publish | `proxmox.go:323` |
| `homeassistant` | `entities-changed` | `null` | Publish | `internal/integrations/homeassistant/conn.go:191`, `216` |
| `homeassistant` | `state` | one `HaEntity` (see below) | Publish | `homeassistant/conn.go:219`, type `conn.go:63-74` |
| `amp` | `instances-changed` | `null` | Publish | `internal/integrations/amp/conn.go:317` |
| `amp` | `console` | `{"instanceId": string, "lines": [AmpConsoleLine]}` | Scoped to `amp/<uuid>/instance/<instanceId>` | `amp/conn.go:573-577`; line type `amp/conn.go:444-450` |
| `amp` | `instance-status` | `{"instanceId": string, "state": string, "uptime": string}` | Scoped (same) | `amp/conn.go:578-582` |
| `moonraker` | `snapshot` | a full `MoonrakerSnapshot` | Publish | `internal/integrations/moonraker/ws.go:203-234`; type `moonraker/conn.go:97-113` |
| `moonraker` | `gcode` | `{"line": string}` | Publish | `moonraker/ws.go:169-173` |
| `moonraker` | `klippy` | `{"state":"ready\|shutdown\|disconnected"}` | Publish | `moonraker/ws.go:174-177` |
| `minecraft` | `console` | `{"serverId": uuid, "lines": [McConsoleLine]}` | Scoped to the server resource | `internal/integrations/minecraft/registry.go:424-429`; line type `minecraft/console.go:8-13` |
| `minecraft` | `status` | `{"serverId": uuid, "status": McStatus}` | Scoped | `registry.go:430-436`; type `minecraft/protocol.go:99-115` |
| `minecraft` | `players-changed` | `{"serverId": uuid, "players": [McPlayer]}` | Scoped | `registry.go:437-441`; type `protocol.go:117-135` |
| `minecraft` | `companion-changed` | `{"serverId": uuid}` | Scoped | `registry.go:292`, `304` |
| `patchpilot` | `run.event` | one of the shapes below | Publish | see below |
| `patchpilot` | `log.line` | `{"runId","hostRunId","hostId": uuid, "line": string}` | Publish | `internal/integrations/patchpilot/orchestrator.go:518-526`, `safety.go:646-651` |
| `patchpilot` | `hosts-changed` | `{"hostId": uuid}` | Publish | `orchestrator.go:587`, `onboarding.go:160`, `194` |
| `patchpilot` | `bootstrap.step` | `{"step","status":"running\|ok\|error","message","code"?}` | Publish | `onboarding.go:197-204`; type `patchpilot/bootstrap.go:14-19` |

Field notes for the payloads above:

- **`HaEntity`** (`homeassistant/conn.go:63-74`): `{entityId, domain, objectId, name, areaId?, category?, state, attributes, lastChanged, lastUpdated}`. The two times are RFC 3339.
- **`AmpConsoleLine`** (`amp/conn.go:444-450`): `{seq, ts (ms), type, source, contents}`.
- **AMP `state`** is a name from `StateNames` (`amp/conn.go:151-162`), for example `stopped` or `running`.
- **AMP `uptime`** is AMP's own string (`amp/conn.go:93`).
- **Moonraker `snapshot`:** `live` is always `true` on the WS push (`ws.go:221`). Pushes are coalesced to about one every 350 ms unless forced (`ws.go:208-212`). Klippy transitions force one (`ws.go:176-177`).
- **Moonraker `klippy`:** the state is the `notify_klippy_*` suffix (`ws.go:174-175`).
- **Minecraft `console` lines** are `{seq, ts (ms), level?, text}`. Backfill frames are never pushed; only live lines are (`registry.go:424-429`).
- **Minecraft `status`:** this is the companion's snapshot `{tps?, mspt?, playersOnline, playersMax, heapUsedMb, heapMaxMb, downstream?[{name,players}]}`.
- **Minecraft `players-changed`:** each player is `{name, uuid?, world?, x?, y?, z?, health?, maxHealth?, food?, level?, gameMode?, pingMs?, heldSlot?}`.

PatchPilot `run.event` has four shapes. Discriminate on which keys are present:

1. **Run finished:** `{"runId", "runStatus": "success|failed|partial|cancelled", "summary"}`
   - `orchestrator.go:284-306`, `handoff.go:131-133`.
2. **Host progress:** `{"runId", "hostRunId", "hostId", "hostName", "hostStatus", "message"}`
   - `orchestrator.go:528-533`.
   - `hostStatus` is `running|success|failed|skipped|cancelled`.
   - The call sites are `orchestrator.go:315`, `338`, `358`, `361-371`, `471` and `514`, plus `handoff.go:59` and `100`.
   - **Ambiguous:** `handoff.go:100` passes a computed `status`, so other values cannot be excluded without reading that function.
3. **Rollback:** `{"runId", "hostRunId", "hostId", "hostName", "rollbackState": "running|done|failed"}`
   - `safety.go:37-39`, `638-642`.
4. The rollback health detail is **not** pushed; fetch it.

#### `health` — no publisher

`authorizeTopic` accepts it (`app.go:491-493`), but no `Publish("health", ...)` exists in `internal/`. Subscribing succeeds and nothing arrives. **Ambiguous** whether it is reserved for later or left over from earlier.

#### Not present

The hub comment mentions "session revocations" delivered per user (`hub.go:193-194`), but no such topic is published. A revocation closes the socket instead, with close code 1008 (a.1).

### a.6 Client recipe

1. Upgrade `GET wss://<host>/api/ws` with `Authorization: Bearer <token>` and no `Origin` header.
2. On open, send `subscribe` for each topic. Wait for `subscribed` or `error`, then fetch the REST state.
3. Dispatch on `type=="event"` and `topic`, and treat unknown events as "refetch".
4. On close: if the code is 1008 with reason "signed out", stop and re-authenticate. Otherwise reconnect with backoff (1 s doubling to 30 s, as the web client does) and resubscribe.

---

## (b) Aperture live-video WebSocket

The client talks directly to Aperture, an external NVR that runs go2rtc. HomeHub only mints the URL.

### b.1 Minting: `POST /api/nvr/{id}/cameras/{cameraId}/stream-token`

- **Request:** no body. `cameraId` must be the **raw camera id**, not a handle: Aperture returns 404 for a handle here (`references/aperture/aperture.md:266-267`; the simulator does the same at `internal/aperturesim/aperturesim.go:191-195`).
- **Permission:** you need an identity and `view` on `<nvr resource>/camera/<cameraId>` (`internal/api/api_aperture.go:141-153`).
- **Errors:**
  - A permission denial returns **404 `camera`**, not 403 (`api_aperture.go:152-153`).
  - An unknown NVR returns 404 `system` (`:146-147`).
  - An upstream failure returns 502 `upstream` (`:149-150`, `:156-157`).
- **CSRF:** this is a POST, so `originGuard` applies. A native request with neither `Sec-Fetch-Site` nor `Origin` passes (`internal/httpserver/server.go:263-280`).
- **Response `ApertureStreamGrant`:** `{ "wsUrl": string, "hasSub": boolean }` (`api_aperture.go:159-162`).
  - Aperture's own `token` field is **dropped** (`internal/integrations/aperture/conn.go:89-94`).
  - There is **no expiry field and no mode field**.
- **Token lifetime:** 5 minutes, valid for one camera (`aperture/conn.go:89`; `aperture.md:246-264`). It gates only the upgrade; an open socket outlives it.
  - Mint a fresh URL on every (re)connect (`aperture.md:263-264`). The web client does that (`web/src/pages/nvr/live-engine.ts:158-160`, `279-287`).
- **URL form:** `wss://<aperture>/api/v1/cameras/{id}/ws?token=<t>`.
  - HomeHub makes Aperture's relative URL absolute, turning `https` into `wss` and `http` into `ws` (`aperture/conn.go:216-221`; `internal/integrations/aperture/aperture.go:87-94`).
  - Append `&q=sub` for the substream when `hasSub` is true (`web/src/pages/nvr/module.tsx:210`; `aperture.md:279-287`).
- **Socket auth** is the query token only. No header or cookie is needed (`aperturesim.go:234`).

### b.2 Socket protocol

This is go2rtc JSON signalling (`aperture.md:289-305`). Every text frame is `{"type": string, "value": string}`.

| dir | frame | notes |
|---|---|---|
| C→S text | `{"type":"webrtc/offer","value":"<SDP>"}` | sent on open in WebRTC mode (`live-engine.ts:228-230`) |
| C→S text | `{"type":"webrtc/candidate","value":"<candidate string>"}` | trickle ICE; only `candidate.candidate`, no sdpMid or mLineIndex, no end marker (`live-engine.ts:214-218`) |
| C→S text | `{"type":"mse","value":"<codec list>"}` | MSE mode (`live-engine.ts:236-237`) |
| S→C text | `{"type":"webrtc/answer","value":"<SDP>"}` | → `setRemoteDescription({type:"answer"})` (`:252-255`) |
| S→C text | `{"type":"webrtc/candidate","value":"<candidate>"}` | → `addIceCandidate({candidate, sdpMid:"0"})`; the web hard-codes `sdpMid` `"0"` (`:257-260`) |
| S→C text | `{"type":"mse","value":"..."}` | sent before the media; see the mime ambiguity below |
| S→C text | `{"type":"error","value":"<message>"}` | in WebRTC mode → fall back to MSE; in MSE mode → fail with that text (`:268-275`) |
| S→C **binary** | fMP4 (init segment, then media fragments) | MSE path only (`aperture.md:305`) |

**WebRTC mode** (`live-engine.ts:199-234`):

1. Create `RTCPeerConnection({iceServers: [], bundlePolicy: "max-bundle"})`. The empty server list means LAN host candidates only, with no STUN or TURN (`:201`; `aperture.md:309-310`).
2. Add recvonly transceivers, video and then audio (`:203-204`).
3. Send the offer, trickle candidates, and apply the answer and the server's candidates.
4. Collect tracks into one `MediaStream` (`:206-213`).
5. If nothing is playing within **5 s**, fall back to MSE (`:23`, `:223-225`).

**MSE mode:**

- The fallback closes the socket and opens a **new** one with a freshly minted URL (`:279-287`).
  - Aperture's doc instead says to reuse the same URL (`aperture.md:316-317`).
  - **Ambiguous:** whether a real Aperture token can be used twice. Minting fresh is always safe.
- On open the client sends `{"type":"mse","value":"avc1.640029,avc1.64002A,avc1.640033,hvc1.1.6.L153.B0,mp4a.40.2,mp4a.40.5,flac,opus"}` (`live-engine.ts:36-37`). The web does not filter this list by `isTypeSupported`.
  - The reference card does filter it (`references/aperture/aperture-live-card.js:248-251`).
  - An iOS client should send only codecs AVFoundation can decode.
- When the server's `mse` frame arrives, create the SourceBuffer. Then append binary frames in order, one append at a time (`live-engine.ts:289-351`).
- The web keeps a **5 s** live window and jumps to `end − 0.4 s` when it falls behind (`:29`, `:322-335`).
- If no data arrives within **9 s**, the stream fails (`:24`, `:238-241`).

**Mime ambiguity (likely web bug):**

- Aperture's doc says the server's `mse` value is the *chosen mime type* (`aperture.md:302`). The reference card passes it straight to `addSourceBuffer(msg.value)` (`aperture-live-card.js:268`).
- The HomeHub web client instead wraps it as `video/mp4; codecs="${value}"` (`live-engine.ts:263`).
- What real Aperture sends cannot be confirmed from the repo, and the simulator never sends `mse`. Accept both forms:
  - If the value starts with `video/` or `audio/`, use it as is.
  - Otherwise wrap it as `video/mp4; codecs="…"`.

**For iOS:**

- WebRTC needs a native WebRTC stack. The signalling above is the whole contract.
- The MSE path delivers fragmented MP4 over binary frames. AVPlayer cannot take those directly; you would need a custom resource loader or a local HLS repackager.
- **Unverified:** neither success path is exercised by the simulator (see b.4).

### b.3 Reconnect and close (web behaviour, for parity)

- A 1006 close shows "the stream connection dropped". Any other code shows `stream closed (<code>)` (`live-engine.ts:184-189`).
  - A rejected upgrade shows up as 1006 in browsers.
  - Per the doc, 401 means a bad, expired or wrong-camera token, and 404 means an unknown handle (`aperture.md:463-465`; simulator `aperturesim.go:236-243`).
- On failure (`live-engine.ts:377-397`):
  1. On the substream, the first failure switches once to the main stream.
  2. After that, back off `min(1000·2^n, 15000)` ms.
  3. Each retry starts with WebRTC and mints a new URL.
- **Stall watchdog:** every **8 s**, check whether `currentTime` moved; if not, fail. A paused video gets `play()` instead (`:25`, `:359-374`).
- **Teardown:** `ws.close()` with no code, `pc.close()`, and `endOfStream()` (`:132-151`).

### b.4 Simulator (`internal/aperturesim/aperturesim.go`) vs real Aperture

- The simulator answers every `webrtc/offer` and `mse` with `{"type":"error","value":"sim: no media pipeline behind this camera"}` and never sends media (`:228-272`). **Neither success path is exercised in-repo.**
- It ignores `q=sub` and always reports `hasSub: true` (`:202`, `:234`).
- Its tokens never expire and can be reused (`:197-198`).
- It accepts any Origin (`:244`). **Ambiguous** whether real Aperture checks Origin; the doc only says WebSockets are not subject to CORS (`aperture.md:43`).
- It closes with 1000 when its read loop ends (`:249`).

---

## (c) Docker container-log WebSocket

There is no dedicated route. Logs use the one-time **terminal ticket** socket `/api/term/{sessionID}` (`internal/httpserver/server.go:80`; `internal/term/term.go:3-11`).

### c.1 Getting a ticket: `POST /api/docker/{id}/containers/{name}/logs`

- **Body:** JSON `{"tail"?: integer 0..10000}`, defaulting to 500 (OpenAPI request schema; `internal/api/api_docker.go:389-392`).
  - There is no `since`, `timestamps` or `follow` option.
  - The server always streams with `Follow: true`, both stdout and stderr, and no timestamps (`internal/term/docker.go:92-97`).
- **Permission:** `view` on `docker/<id>/container/<name>` (`api_docker.go:377-380`).
- **Errors:**
  - Permission denied returns 403.
  - An unknown integration or container returns 404 (`:371-373`, `:381-388`).
  - An unreachable host returns 502 (`:374-375`).
- **Response `TermSession`:** `{"sessionId", "wsPath": "/api/term/<sessionId>", "credential": null}` (`api_docker.go:394-395`).
- **Ticket rules:**
  - The ticket is 24 random bytes, base64url-encoded (`term.go:63-70`).
  - It can be used **once**, within **30 s** (`term.go:30`, `73-84`).
  - It is bound to the **user** who created it (`term.go:78`).

### c.2 Upgrading: `GET <wsPath>` on the HomeHub origin

- Auth works exactly as for `/api/ws`: cookie, or `Authorization: Bearer` (`server.go:214-224`).
- With no identity the upgrade gets **401** (`server.go:351-355`).
- An expired, already-used or other-user ticket gets **404 JSON `session_expired`** (`server.go:357-366`).
- Origin is checked as for `/api/ws` (`server.go:369-380`); omitting the Origin header is fine. Compression is disabled (`server.go:379`).
- The web client builds `ws(s)://<location.host><wsPath>` (`web/src/pages/docker/container-detail.tsx:477-479`).

### c.3 Frames

- **S→C binary:** raw log bytes (`docker.go:118-125`).
  - **TTY container:** the bytes are sent verbatim (`docker.go:119-120`; the TTY flag is read at `api_docker.go:393`).
  - **Non-TTY container:** Docker's 8-byte multiplex headers are stripped. stdout and stderr are **interleaved with no marker**, and `\n` becomes `\r\n` (`docker.go:121-124`, `146-163`).
  - Frame boundaries do **not** follow line boundaries.
- **S→C text:** `ControlFrame` `{"type", "cols"?, "rows"?, "message"?}` (`term.go:111-125`).
  - `{"type":"exit","message":"log stream ended"}`: the follow stream hit EOF, because the container stopped or was already stopped after the tail (`docker.go:129`).
  - `{"type":"error","message":"<err>"}`: opening the logs failed, or the copy failed mid-stream (`server.go:395-398`; `docker.go:98-100`, `126-128`).
- **C→S:** everything is read and **ignored** (`docker.go:108-116`). The web sends resize and keystroke frames only because it reuses the terminal pane (`web/src/components/terminal.tsx:123-130`, `167-172`). The read limit is 64 MiB (`server.go:142`, `392`).
- **Keepalive:** the server sends a WebSocket ping every 30 s (`term.go:86-109`; `docker.go:106`).

### c.4 How it ends

- **Normal end:** an `exit` or `error` text frame, then close **1000 "session closed"** (`server.go:399`).
- **Logout or revocation:** close **1008 "signed out"** at once, or within 30 s for other session ends (`server.go:403-440`).
- **Client close:** cancels the Docker stream (`docker.go:108-116`).
- **No auto-reconnect** in the web client (`terminal.tsx:51-52`). A manual reconnect mints a new ticket and replays `tail` lines, so duplicates appear (`container-detail.tsx:505-509`).

## Local discovery (Bonjour)

A running server announces itself on its LAN over multicast DNS:

- **Service:** `_homehub._tcp.local.`, instance `HomeHub (<hostname>)`, SRV on the HTTP port (8080 by default),
  A records for the interface the question came in on. Docker bridges, VPN interfaces and loopback are skipped.
- **TXT:** `version=<server version>`, `path=/`, and `url` + `scheme` for the address clients should use:
  `HOMEHUB_ADVERTISE_URL` (set it to the reverse-proxied https URL), else the App URL setting when it is not a
  loopback address. Without either, `scheme=http` and no `url`: clients use the SRV host and port directly.
  `name=<HOMEHUB_NAME>` when that variable is set.
- **Confirm** a found server with the unauthenticated `GET /api/setup/status` (`version`, `needsSetup`).
- The responder shares UDP 5353 with other responders on the host, answers only for its own names, announces at start
  and every 5 minutes, and sends a goodbye (TTL 0) on shutdown. `HOMEHUB_MDNS=off` turns it off.

## Demo server

`homehub demo` runs a read-only demo. It is a separate process with a database of its own, never a switch on a real
instance. The apps ship the demo built in instead of calling a hosted demo: `homehub demo-snapshot <dir>` runs the demo
once and saves every read it answers as JSON (`demo/fixtures`, see `demo/README.md`). Hosting the demo is optional.

- **Database:** wiped and seeded on every start. It must be empty or already the demo's (marked by the table
  `homehub_demo_instance`); any other database is refused, never wiped.
- **Data:** simulated Proxmox, Aperture cameras, TrueNAS, AMP game servers and Tailscale, served on loopback by the
  built-in simulators. Nothing real is configured or reachable. The shipped unit also denies all non-loopback traffic.
- **Account:** `demo`, Viewer role, no password. `POST /api/auth/demo` (unauthenticated; a real server answers 404)
  returns `{id, token, name}` like `POST /api/auth/devices`. At most 5 sign-ins per address in a burst, one per
  10 seconds after that. `GET /api/setup/status` says `demo: true`.
- **Read-only:** every request other than GET, HEAD and OPTIONS answers `403 {"code":"demo_read_only"}`, except
  `POST /api/auth/demo` and `POST /api/auth/logout`.
- **Running it:** `deploy/homehub-demo.service` (loopback port 8099, restart daily so the demo starts fresh), behind
  a TLS reverse proxy for the public URL.

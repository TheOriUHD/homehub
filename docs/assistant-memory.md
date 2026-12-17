# Assistant memory, appointment types, routines and proactive messages

What the server offers for the assistant's personal layer, for the web UI and
native clients. `api/openapi.yaml` is the contract; this page is the map.

Everything here is **per person**: every endpoint acts for the signed-in
account only, and no account can see or change another's rows (a foreign id
answers 404). There is no admin view of someone else's memory.

## Endpoints

| Area | Endpoints |
|---|---|
| Memory | `GET/POST /assistant/memories`, `PUT/DELETE /assistant/memories/{id}` |
| Appointment types | `GET/POST /assistant/patterns`, `PUT/DELETE /assistant/patterns/{id}` |
| Reminders | `GET/POST /assistant/reminders`, `DELETE /assistant/reminders/{id}` (cancels) |
| Routines | `GET/POST /assistant/routines`, `PUT/DELETE /assistant/routines/{id}`, `POST /assistant/routines/{id}/run` |
| Preferences | `GET/PUT /assistant/proactive` |
| Inbox | `GET /assistant/proactive/feed`, `POST /assistant/proactive/feed/{id}/read` |

- **Memory** kinds: `fact`, `preference`, `person`, `place`. `source` says who
  saved it (`assistant` from a chat, `user` from the UI). `pinned` keeps it in
  every chat's context.
- **Appointment types** (`AssistantEventPattern`): duration, location, notes,
  calendar, reminder offsets, follow-up window (`followUpMinDays`/`MaxDays`)
  and mode `off | suggest | book`. `source: learned` with `confirmed: false`
  is one the server noticed in the calendar; `PUT` confirms it, `DELETE`
  dismisses it for good. `nextDueFrom`/`nextDueUntil` is the window the next
  one belongs in. Names are unique per person regardless of case (409).
- **Routines**: a prompt on a cron `schedule` in a `timezone` (at least 15
  minutes apart); `scheduleText` is the schedule in words. Runs are
  read-only: nothing that changes a system runs unattended. `run` answers
  with the inbox entry it delivered, or 409 while it is already running.
- **Preferences** (`AssistantProactivePrefs`): master switch `enabled`,
  `followUps`, `eventHeadsUp` + `headsUpMinutes`, `morningBrief` +
  `morningBriefTime`, `initiatives`, quiet hours `quietStart`/`quietEnd`
  (HH:MM, local), `maxPerDay`. `initiatives` is optional in a `PUT`: a client
  that leaves it out keeps the stored value.

## Proactive messages

The assistant starts conversations on its own. Each one is an inbox entry
(`AssistantProactiveEntry`) with a `kind`:

| kind | what | gated by |
|---|---|---|
| `reminder` | a reminder the person asked for | nothing: goes out on time |
| `routine` | a routine's result | nothing: the person scheduled it |
| `follow_up` | the next appointment of a type is due (suggested or booked) | `followUps`, quiet hours, cap |
| `heads_up` | an event starts soon, with what to know | `eventHeadsUp`, quiet hours, cap |
| `brief` | the morning brief | `morningBrief` (quiet hours move it) |
| `initiative` | the assistant decided by itself: news on an interest (with links), an addition to an earlier message, something it noticed | `initiatives`, quiet hours, cap; at most twice a day |

Clients must treat `kind` as open: show an unknown kind with a neutral icon.

Every entry has a `conversation` (`p-…`). Opening it shows the assistant's
message as the first turn; the person replies in that conversation like in
any chat, and the assistant has the context.

### Delivery

One message reaches the person on every surface at once:

- **Live**: websocket topic `assistant.proactive`, delivered only to the
  owner; the payload is the `AssistantProactiveEntry`.
- **Push** (APNs): event type `assistant` in the notification preferences.
  Title is the entry's title (or "Reminder", "Morning brief", "Coming up: …",
  "Routine: …"), body the text, `threadId` `assistant`, link
  `/assistant?conversation=<conversation>`. Open that conversation on tap.
- **Telegram**, when linked: the same text, and it is added to the Telegram
  thread so a reply there has the context.

Mark an entry read with `POST /assistant/proactive/feed/{id}/read` when the
person opens it. The web marks every entry of a conversation read when it is
opened by link.

### Text

Message text is plain prose and may contain markdown links
(`[title](https://…)`), most often in `initiative` messages, which end with
the pages they rest on. Render links; do not show raw markdown.

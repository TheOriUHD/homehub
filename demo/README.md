# Built-in demo data

`fixtures/` is what HomeHub's read-only demo answers, for apps that ship the
demo built in (no server, no sign-in): every GET the demo can serve, saved as
JSON.

- `fixtures/index.json` lists the replies: `template` (the path in
  `api/openapi.yaml`, without `/api`), `path` (the concrete path, ids filled
  in), `status` and `file`.
- The data comes from the built-in simulators (Proxmox, Aperture cameras,
  TrueNAS, AMP game servers, Tailscale) and the `demo` Viewer account. The
  ids are random per run: map requests by `template` and use the ids the
  replies themselves contain.
- Changes are not part of the demo: a built-in demo should answer them like
  the server would, with `403 {"code":"demo_read_only"}`.

Regenerate after API changes (needs an empty PostgreSQL database; it is
wiped):

    HOMEHUB_DATABASE_URL=postgres://.../empty_db HOMEHUB_DATA_DIR=/tmp/hh-demo \
      go run ./cmd/homehub demo-snapshot demo/fixtures

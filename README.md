# Outpost

Outpost is the post where AI patrollers file their patrol journals. It keeps
the patrol playbooks, hands each patroller a mission, receives the journal, and
tracks what is still open. It does not run checks or call an AI itself: the
patrollers run on their own servers (for example as a TimeWeaver task) and talk
to Outpost over HTTP.

It is one static Go binary with no external modules and an embedded web
console, sized for a Raspberry Pi Zero 2 W on a local network.

## How a patrol works

```text
patroller (AI on a server)                 Outpost
  first run: POST /api/v1/enroll  ───────▶ registration token → credential
  GET  /api/v1/missions/next      ───────▶ playbooks, allowed commands, directives,
                                            open issues, carry-over checks, deadline
  ...investigates read-only...
  POST /api/v1/journals           ───────▶ journal stored; findings become issues;
                                            resolved issues close; directives marked handled
```

- **Missions** are snapshots. A playbook changed after a mission was issued
  applies from the next mission.
- **Missed patrols.** Each patroller has an expected daily window (Outpost does
  not schedule; the window only detects misses). No mission in the window, or
  no journal by the mission deadline, opens a *missed* issue. A late journal is
  still accepted and closes it.
- **Issues** are findings tracked by a stable `key` per patroller. Reporting the
  same key again increments its count instead of opening a duplicate. Open
  issues ride along in every mission until a patroller resolves them with
  evidence or the operator closes them.
- **Directives** are one-off instructions from the operator, handled before
  the playbook. They end after one patrol by each target, on a date, or by hand.

## Roles

| Role | How it signs in | Can do |
|---|---|---|
| Admin | Web console login | Everything. Issues and revokes tokens, chooses whether writer changes need approval. |
| Patroller | Per-server bearer credential (180 days, renewable) | Get its own mission, submit its own journal. |
| Playbook writer | Bearer API token | Read playbooks, journals, issues; write playbook versions, including allowed commands. |

**Writer changes.** By default a playbook writer's versions, including
allowed commands, patrollers and new playbooks, apply immediately; every
version records its author and earlier versions stay in the history. The
admin can switch to review mode on the Access page: then changes to allowed
commands or patrollers, and new playbooks, wait for approval, while
instruction-only changes still apply at once.

Outpost's guardrails are advisory. The patroller's environment (a dedicated
low-privilege OS account, the AI tool's own command allowlist) is what actually
enforces read-only behaviour.

## Run

```bash
go run ./cmd/outpost -listen 0.0.0.0:6877 -data /var/lib/outpost
```

On first start Outpost writes a one-time `setup-token` file into the data
directory. Open the console, enter it, and create the administrator; the file
is deleted afterwards.

| Flag | Default | |
|---|---|---|
| `-listen` | `127.0.0.1:6877` | Use `0.0.0.0:6877` to serve the local network. |
| `-data` | `outpost-data` | State file, journals, setup token. |
| `-secure-cookies` | `false` | Set when served over HTTPS. |

Build for the Pi:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o outpost ./cmd/outpost   # 64-bit OS
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags="-s -w" -o outpost ./cmd/outpost   # 32-bit OS
```

## Storage

- `outpost-state.json` — patrollers, token hashes, playbooks with every
  version, missions, issues, directives, journal index. Written atomically
  (temp file, fsync, rename) and only when something changes; token last-used
  times are batched to spare the SD card.
- `journals/*.md` — one file per journal. The first line is an HTML comment
  with the journal's metadata, so the folder stays readable on its own.

Back up the whole data directory.

## Security notes

- No secret is stored in clear: tokens are SHA-256 hashed, the admin password
  uses PBKDF2-SHA256. Token values are shown once.
- The session cookie is `HttpOnly` and `SameSite=Strict`. State-changing admin
  requests also need the `X-Outpost-Request: 1` header and a matching `Origin`,
  so a web page you happen to visit cannot drive the console.
- Repeated failed sign-ins, setup attempts or enrollments from one address are
  blocked for 10 minutes.
- Journal Markdown is rendered with all raw HTML escaped; links are limited to
  http, https, mailto and relative URLs.

## API

`GET /api/help` returns the live contract: every route, who may call it, the
request body, the patroller and writer workflows, and the guardrails. Point an
AI at it first.

## Layout

```text
cmd/outpost        server entrypoint
internal/core      domain model, rules and persistence
internal/httpapi   HTTP API, auth, /api/help
internal/webui     embedded console (HTML, CSS, JS; ko / en / ja)
internal/markdown  safe Markdown renderer
internal/patrol    host collectors and analysis from the previous version,
                   to become the standalone outpost-probe CLI
```

## Not yet

- `outpost-probe`: a one-shot CLI built from `internal/patrol` that prints a
  baseline JSON summary for patrollers to start from.
- A small patroller wrapper script (enroll, get mission, run the AI, submit).

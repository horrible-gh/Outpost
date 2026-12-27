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
| Admin | Web console login | Everything. Approves playbook drafts, issues and revokes tokens. |
| Patroller | Per-server bearer credential (180 days, renewable) | Get its own mission, submit its own journal. |
| Playbook writer | Bearer API token | Read playbooks, journals, issues; propose playbook versions. |

**Approval rule.** A writer's change to `allowed_commands` or to the
patrollers a playbook applies to, and any new playbook from a writer, waits
for the admin. Instruction-only changes apply immediately. The allowed-command
list is what patrollers use to restrict themselves, so an AI must not be able to
widen it on its own.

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

### Build for Raspberry Pi (Linux ARM64)

The standard deployment target is a Raspberry Pi running a 64-bit Linux OS.
From the repository root, with Go 1.24 or newer installed:

```bash
bash scripts/build.sh
```

The script always cross-compiles a static Linux ARM64 (ARMv8.0) executable,
regardless of the build host, and replaces the root `outpost` binary only
after a successful build. The equivalent Go command is:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOARM64=v8.0 go build -trimpath -ldflags="-s -w" -o outpost ./cmd/outpost
```

Every successful push to `main` also produces an **outpost-linux-arm64**
artifact in GitHub Actions. Download the artifact ZIP, extract its
`outpost-linux-arm64.tar.gz`, and verify the extracted executable:

```bash
tar -xzf outpost-linux-arm64.tar.gz
sha256sum -c SHA256SUMS
```

Replace the deployed executable using the existing service's stop/start
procedure. Keep the configured data directory and service flags unchanged.
The archive contains no production state or credentials. A 32-bit OS cannot
run this ARM64 executable; `uname -m` should report `aarch64` and
`getconf LONG_BIT` should report `64`.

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

## Browsing long histories

The console requests **20 rows per page**, rather than appending every journal,
issue, directive, token or playbook version to the screen. Filters apply before
pagination, and older records remain available through the next/previous page
controls. Pagination does not delete journals, versions, missions or other
stored history.

List APIs support an opt-in `page=1&limit=20` query. The response keeps its
collection key (`journals`, `issues`, `playbooks`, `versions`, `directives`,
`tokens`, `patrollers` or `roster`) and adds `total`, `page`, `limit`, `has_more`.
`total` counts **all matches of the current filters**, not just the returned rows.
Pages start at 1; the default page size is 20 and the maximum is 200. A page beyond
the end is clamped to the last page (or page 1 for an empty result). Invalid or
non-positive page/limit values return 400. Ordering is stable for equal timestamps.

- **Journals:** `patroller`, `status`, `from`, `until`. `from` is inclusive and
  `until` is exclusive, both RFC3339 timestamps including an explicit timezone.
  `summary=1` returns list fields and a findings count without findings, file paths
  or Markdown. Select `/api/v1/journals/{id}` for the full journal. The legacy
  `before` cursor remains supported for non-paged requests; it cannot be combined
  with page/summary/date queries.
- **Issues:** `patroller`, `status=open|closed`; `summary=1` omits journal IDs.
  `counts.open` and `counts.closed` respect the patroller filter independently of
  the selected status. Matching issues are sorted before the page is selected, so
  a recurring old issue reported again can appear at the top.
- **Playbooks:** paged `/api/v1/playbooks` returns summaries and accepts
  `group=pending|active|inactive`, with counts for all groups. A pending draft
  and its currently active playbook can appear in their respective groups.
  `/api/v1/playbooks/{id}?view=current` returns only the active version (or latest
  when none is active), plus `version_count`. `/api/v1/playbooks/{id}/versions`
  pages through metadata, newest version first; add `/{version}` to read one full
  historical version. These routes use the same admin/writer read permissions.
- **Directives:** `status=active|ended` and optional `target`.
- **Tokens:** `kind=writer|patroller|enrollment` and
  `status=active|expired|revoked`. Hashes are not exposed.
- **Patrollers:** paged rows include applied playbook names/versions and the
  current credential expiry, avoiding downloads of all playbook and token history.
- **Overview:** `page`, `limit`, `summary=1` page the roster without full mission
  instruction snapshots. `roster_counts` gives counts across the complete roster.
  `counts_only=1` skips roster construction for navigation badges.

Legacy list requests without `page` or `summary=1` keep their existing response
shapes for external patrollers and playbook writers. The console uses the bounded
queries above; journal bodies and playbook instruction versions are fetched only
when selected.

The playbook editor's **View playbook** button opens the current editor content,
including unsaved changes, in a large Markdown reader. It starts at **14px**, has
text-size controls, and closes with Escape or Close. Historical versions and
journal bodies can use the same reader. Rendering stays in the browser and uses
bundled code; raw HTML is displayed as text and links use an allowlist.

Journal lists and documents scroll independently within the window. Playbook
lists and editing panes do the same, and long tables, version histories, command
lists and roster boards have bounded scroll areas. Paging a list or version
history preserves unfinished forms in the adjacent pane.

### Validation

Run `go test ./...` for the server and API regression tests. An optional browser
integration check uses Playwright installed in your Node environment:

```bash
node scripts/ui-smoke.cjs
```

It builds and starts a local server with temporary synthetic records, exercises
multiple pages, filters, preserved forms, the Markdown reader and mobile layouts,
then removes its test data. `OUTPOST_GO`, `OUTPOST_TEST_BINARY` and
`OUTPOST_CHROMIUM` can select an existing compiler, server binary or browser.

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

## License

[MIT License](LICENSE) - Copyright (c) 2026 horrible-gh.

The executable contains the Go runtime and standard library. Ship `LICENSE` and
[`THIRD_PARTY_NOTICES.txt`](THIRD_PARTY_NOTICES.txt) with every copy of the executable; the
CI archive already includes both.

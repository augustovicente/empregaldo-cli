# empregaldo-cli

Local-first brain for job-search and concurso (public-exam) tracking: a SQLite
database plus a small CLI (`emp`) that an AI agent reads and writes, instead of
the agent re-reading piles of markdown on every run.

- **Two domains:** job applications and concursos. Everything user-specific
  (market scope, salary floors, exclusions, sources, thresholds) lives in
  `profile_preferences` — never in schema, skills, prompts or code.
- **Whitelabel:** ships schema, CLI and empty templates; no personal
  information in this repository. Onboarding fills each owner's data.
- **Single writer:** only `emp` touches the database; markdown files are
  generated views (`emp export`), never the source of truth.
- **Exit codes carry meaning:** `0` ok · `1` error · `2` not found ·
  `3` policy conflict (duplicate / cooling / exclusion), so an agent can
  branch without parsing output.

## Setup

Requires Go 1.23+ (or a prebuilt binary — brew formula is a placeholder until
the first release).

```sh
# from a clone of this repository
go install ./cmd/emp          # installs the `emp` binary into GOBIN
# brew install augustovicente/tap/empregaldo-cli   # placeholder: no release yet

cd /path/to/your/bot-home      # wherever this instance should keep its data
emp init                       # creates data/empregaldo.db, runs migrations
emp profile list               # empty until preferences are seeded
```

`emp init` is idempotent: running it again succeeds and changes nothing.
The database path is `data/empregaldo.db` under `--home` (default: current
directory), or wherever `EMPREGALDO_DB` points.

## Everyday usage

```sh
emp run start --kind job_applications --target 10   # open a run

emp app check https://jobs.example.com/role/123     # dedup + cooling gate
# → DUP: already applied: #42 status=submitted …   exit 3 → skip

emp app submit --url https://jobs.example.com/role/123 \
  --company "Example Corp" --role "Engineer" --source boardx --pack pack-042
emp app block --url https://jobs.example.com/role/999 --reason captcha
emp app status 42 interview
emp app reject 43               # shortcut for: app status 43 rejected
emp app list --status submitted --json
emp app list --today --compact  # date · company · role · status, one line each
emp app list --since 2026-12-01 --limit 20

emp summary                     # one compact digest (alias: emp status)
emp summary --json              # stable keys for agents

emp run finish --summary "…counts are computed, not remembered…"
emp stats funnel --json          # last 30 days: by status, source, blocks
emp export readme --out memory/applications-README.md
```

Every read command takes `--json`; every write runs in a single transaction
and appends an `audit_log` row (`--actor`, default `agent`). The `stats`
subcommands default to the last 30 days; pass `--since YYYY-MM-DD` to use
another window.

`emp summary` is the one-call digest for agents: applications submitted
today, totals by status, open concursos ordered by their next deadline
(nearest first) and pending owner actions (tracked deadlines due within 7
days, including overdue ones, plus non-archived emails marked
`action_needed`). `emp status` is an alias.

`emp app list` filters by effective date with `--since YYYY-MM-DD` or
`--today` (submission date, falling back to the created date), caps rows with
`--limit N` and prints one line per application with `--compact`. Without the
new flags the output and JSON are exactly as before.

Legacy data can be migrated once and re-run safely (idempotent):

```sh
emp import readme private/applications/README.md
emp import logs .tmp/run1/submitted.log
```

Accepted formats:

- **readme** — a markdown table whose header includes a `company`/`role`
  column and a `status`/`url` column (aliases: employer, title, link, pack,
  submitted, notes, …). Other tables in the same file are ignored. Rows
  without a URL get a stable dedup key derived from company + role.
- **logs** — one record per line, `company | role | url | status`
  (status optional, defaults to `submitted`); blank lines and `#` comments
  are skipped.

Both are idempotent: a row whose dedup key already exists is skipped, so
importing twice never duplicates anything.

## Documentation

- Architecture & ER chart: `docs/architecture.md`
- Migrating an existing bot instance: `docs/migration.md`
- CLI reference (verb → table mapping, DDL and the table/column reference):
  `docs/cli-reference.md`, regenerated with `go run ./cmd/emp schema >
  docs/cli-reference.md` and `go run ./cmd/emp schema --tables >>
  docs/cli-reference.md`. The same reference is available at runtime:
  `emp schema --tables` (or `emp schema tables`).

## Status

The full §6 command surface is implemented and tested:

`init` · `summary` (alias `status`) · `schema` · `profile get|set|list` ·
`app check|add|submit|block|skip|status|reject|list` ·
`run start|finish|list` · `email log|list` · `concurso add|update|list|due|action` ·
`deadline add|due|done` · `lesson add|get` · `source list|add` ·
`stats funnel|responses-by-source|blocked` · `export readme|insights|report` · `import readme|logs`

## Tests

```sh
go build ./... && go vet ./... && go test ./...
```

Table-driven tests with temp-dir databases; fixtures are synthetic only.

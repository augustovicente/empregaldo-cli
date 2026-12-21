# Architecture — empregaldo-cli

Condensed from the architecture proposal this project implements. The
principle: **markdown becomes a view, the database becomes the truth, and the
AI stops being the database.** The agent still decides and writes prose, but
any fact it needs to look up ("was this applied?", "is this company cooling?",
"when does this close?") it asks the `emp` CLI, which answers deterministically
in milliseconds.

## The 4 layers

1. **Schedulers & chat** (unchanged role): schedules, browser, mail, approvals.
   Prompts shrink to "run `emp run start`, act, record with `emp` commands".
2. **AI agent** (any model): reads `emp … --json` output instead of long
   markdown files; keeps the judgement work (fit assessment, tailoring,
   classification).
3. **`emp` CLI + SQLite** (the heart): one static Go binary, no runtime to
   install, WAL mode. Enforces dedup, cooling periods and schema constraints;
   answers queries; logs every write with a timestamp and actor in `audit_log`.
4. **Generated views & files**: `emp export` regenerates markdown views
   (pack table, summaries). Packs (CV/letter folders) stay as files.

What does not change: owner-approval flows, the `share/` vs `private/`
whitelabel split, and durable one-liner memory for rules of thumb. The DB
holds state; memory holds rules of thumb.

## Layers diagram

```mermaid
flowchart TD
    L1["1 · Schedulers & chat<br/>schedules, browser, mail, approvals"] --> L2
    L2["2 · AI agent<br/>reads emp --json, keeps judgement work"] --> L3
    L3["3 · emp CLI + SQLite<br/>constraints, dedup, cooling, audit"] --> L4
    L4["4 · Generated views<br/>markdown from emp export"] --> L2
```

## Entity-relationship chart

Solid links are foreign keys; `tracked_deadlines` links polymorphically
(domain + ref_id, no hard FK) so one reminder flow serves both domains.
`job_sources`, `job_companies` (by name) and `job_ats_lessons` (by ATS name)
are logical references enforced by the CLI, which is the only writer.

```mermaid
erDiagram
    profile_preferences {
        TEXT key PK
        TEXT value
        TEXT scope "private | global"
        TEXT updated_at
    }
    audit_log {
        INTEGER id PK
        TEXT at
        TEXT actor "automation | owner | agent"
        TEXT command
        TEXT detail
    }
    job_companies {
        INTEGER id PK
        TEXT name UK
        DATE cooling_until
        TEXT notes
        TEXT size_class "sm | mid | enterprise"
    }
    automation_runs {
        INTEGER id PK
        TEXT date
        TEXT kind "job_applications | job_email_scan | concurso_scan"
        INTEGER target
        INTEGER submitted
        INTEGER blocked
        INTEGER skipped
        TEXT model
        TEXT summary
    }
    job_sources {
        TEXT name PK
        TEXT kind "apply | discovery"
        INTEGER applications
        INTEGER responses
    }
    job_ats_lessons {
        INTEGER id PK
        TEXT ats
        TEXT area
        TEXT lesson
        INTEGER hits
    }
    job_applications {
        INTEGER id PK
        INTEGER job_company_id FK
        TEXT role
        TEXT location
        TEXT url
        TEXT url_hash UK
        TEXT source
        TEXT ats
        TEXT pack_dir
        TEXT status "prepared | submitted | blocked | skipped | rejected | interview | offer | withdrawn"
        TEXT submitted_at
        INTEGER automation_run_id FK
        TEXT salary_answer
        TEXT evidence_path
        TEXT notes
    }
    job_application_events {
        INTEGER id PK
        INTEGER job_application_id FK
        TEXT at
        TEXT kind "submitted | status_change | email_in | email_out | blocked | note"
        TEXT detail
    }
    job_application_blocks {
        INTEGER id PK
        INTEGER automation_run_id FK
        TEXT url_hash
        TEXT reason "captcha | email_code | dead_link | language | login_gate | stack_mismatch | other"
        TEXT ats
        BOOL resolved
    }
    job_application_emails {
        INTEGER id PK
        TEXT message_id UK
        TEXT at
        TEXT from_addr
        TEXT company
        INTEGER job_application_id FK
        TEXT kind "interview_invite | recruiter_question | test | rejection | confirmation | other"
        BOOL action_needed
        TEXT approval_state
        BOOL archived
    }
    concursos {
        INTEGER id PK
        TEXT orgao
        TEXT cargo
        TEXT banca
        REAL salario_bruto
        TEXT level
        TEXT modality "efetivo | clt | pss"
        TEXT city
        TEXT state
        DATE inscricao_open
        DATE inscricao_close
        DATE prova_date
        REAL taxa
        TEXT isencao_window
        BOOL isencao_done
        TEXT status "edital_previsto | aberto | encerrado | resultado"
        TEXT link
        TEXT notes
    }
    concursos_actions {
        INTEGER id PK
        INTEGER concurso_id FK
        TEXT at
        TEXT kind "inscrito | isencao_pedida | consulta_gabarito | recurso | reminder_sent"
        TEXT detail
    }
    tracked_deadlines {
        INTEGER id PK
        TEXT domain "concurso | job_application | personal"
        INTEGER ref_id
        TEXT title
        TEXT due_at
        BOOL done
        BOOL reminded
    }

    job_applications }o--|| job_companies : "job_company_id"
    job_applications }o--o| automation_runs : "automation_run_id"
    job_application_events }o--|| job_applications : "job_application_id"
    job_application_blocks }o--o| automation_runs : "automation_run_id"
    job_application_emails }o--o| job_applications : "job_application_id"
    concursos_actions }o--|| concursos : "concurso_id"
```

`tracked_deadlines.ref_id` points at either `concursos.id` or
`job_applications.id` depending on `domain` — a polymorphic link (dashed in the
proposal's chart), which is why it has no FK here.

## Schema — the 13 tables

| Table | Domain | Purpose |
|---|---|---|
| `profile_preferences` | shared | key/value preferences; read by every flow |
| `job_companies` | jobs | companies, UNIQUE name, `cooling_until` gate |
| `job_applications` | jobs | the pack index; `url_hash` UNIQUE makes double-apply impossible |
| `job_application_events` | jobs | append-only history (submitted, status_change, blocked, …) |
| `job_application_blocks` | jobs | blocked attempts with reason, per run |
| `job_sources` | jobs | source registry with application/response counters |
| `job_application_emails` | jobs | classified recruiter mail, approval state |
| `job_ats_lessons` | jobs | ATS quirks learned per run, served back next run |
| `concursos` | concursos | public-exam rows (orgao/cargo/banca + dates) |
| `concursos_actions` | concursos | actions taken per concurso (inscrito, isenção, …) |
| `automation_runs` | cross | one row per automation execution, any domain |
| `tracked_deadlines` | cross | one generic reminder feed for both domains |
| `audit_log` | shared | who wrote what, when (actor: automation/owner/agent) |

Naming rule: every table carries its domain as a prefix (`job_*`,
`concursos_*`, `tracked_*`, `automation_*`, `profile_*`, `audit_*`), so a
joined query is readable without a legend.

**Constraints do the guarding.** `job_applications.url_hash` UNIQUE makes
double-apply physically impossible; `job_companies.cooling_until` is checked by
`emp app check` before any insert; FKs and CHECK lists stop typo-states.

Indexes: `job_application_events(at)`, `tracked_deadlines(due_at) WHERE done=0`,
`job_applications(status, submitted_at)`, `concursos(inscricao_close)`.

## Core vs preference — the whitelabel rule

The architecture tracks two domains, full stop: **job applications** and
**concursos** (public exams). Everything user-specific is *preference* — data
that happens to belong to one owner — and must live in `profile_preferences`
(or the external tracker's config), never in schema, skills, prompts or code.

| Item | Verdict | Where it lives |
|---|---|---|
| Scan → dedup → prepare pack → submit → track status → mail follow-up | **core** | `job_*` tables + skills |
| Edital scrape → filter → deadlines → inscrição actions → reminders | **core** | `concursos_*`, `tracked_deadlines` |
| Email classification with approval-before-send | **core** | `job_application_emails` |
| Market scope, target regions, relocation path | preference | `profile_preferences` (`jobs.*` keys) |
| Submission volume targets | preference | `profile_preferences` (`jobs.daily_target`) |
| Salary rules and floors | preference | `profile_preferences` (`jobs.salary_*`) |
| "Never apply to X" exclusions | preference | `profile_preferences` (`rules.never_apply_to`), enforced by `emp app check` |
| Contact aliases, mail exceptions | preference | `profile_preferences` (`contact.*`) |
| Board lists and digest sizes | preference | `job_sources` rows + profile keys |
| Dates or deadlines inside prompts | **anti-pattern** | `tracked_deadlines` rows only — no date may exist in any prompt |
| Users with no interest in one domain | fine | tables stay dormant; no uninstall needed |

Consequence: the shipped project contains the schema, the `emp` CLI, generic
skills and *empty* preference keys. Onboarding asks each new owner the
questions that fill them. No personal data — countries, salaries, employers,
thresholds, aliases — exists anywhere in this repository.

## Data separation

- `data/empregaldo.db` — local-only, gitignored; contains personal rows, the
  schema is generic.
- `private/` — packs, CVs, evidence; never shared.
- Generated views (e.g. the applications README) are rewritten from the DB by
  `emp export`; markdown is never the source of truth.

## Versioned schema, unversioned data

`internal/db/schema.sql` plus numbered migrations (`internal/db/migrations/`)
ship in git; the database never does. `emp init` is idempotent — `CREATE TABLE
IF NOT EXISTS` and a `schema_migrations` table make re-running it a no-op, so
re-cloning or upgrading can't destroy local state.

## Repository layout

```
cmd/emp/main.go            # entrypoint → static binary `emp`
internal/cli/              # dispatch, exit codes
internal/db/               # connection (WAL, foreign_keys), migration runner,
                           # schema.sql + migrations/ (embedded)
internal/commands/         # one file per verb: init, schema, profile, app,
                           # run, email, concurso, deadline, lesson, source,
                           # stats, export, import
internal/export/           # view templates (embedded), rendered by emp export
docs/                      # architecture.md, migration.md, cli-reference.md (emp schema)
```

Exit codes are part of the contract: `0` ok · `1` usage/runtime error ·
`2` not found · `3` policy conflict (duplicate, cooling, exclusion). Every
read command accepts `--json`; every write runs in one transaction and appends
one `audit_log` row (actor from `--actor`, default `agent`).

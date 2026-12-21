# empregaldo-cli

Local-first brain for job-search and concurso (public-exam) tracking bots: a SQLite
database plus a small CLI (`emp`) that an AI agent reads and writes, instead of the
agent re-reading piles of markdown on every run.

- **Two domains:** job applications and concursos. Everything user-specific
  (market scope, salary floors, exclusions, sources, thresholds) lives in
  `profile_preferences` — never in schema, skills, prompts or code.
- **Whitelabel:** ships schema, CLI, skills and empty templates; `personal-setup`
  fills in each owner's data. No personal information in this repository.
- **Single writer:** only `emp` touches the database; markdown files are generated
  views (`emp export`), never the source of truth.

## Status

Under construction — foundation phase. See `docs/` for architecture and CLI reference.

## Setup (for any bot or user)

```sh
brew install augustovicente/tap/empregaldo-cli   # or: go install ./cmd/emp
emp init            # creates data/empregaldo.db, runs migrations
emp profile list    # empty until personal-setup runs
```

## Documentation

- Architecture & ER chart: `docs/architecture.md`
- CLI reference: `emp schema` (also `docs/cli-reference.md`)
- Skills shipped for agent use: `skills/`

-- empregaldo schema v1 — 13 tables, domain-prefixed names.
-- Core schema only: no personal data, no thresholds, no scope values.
-- Every statement is CREATE ... IF NOT EXISTS so `emp init` is idempotent.

-- ── identity & preferences (single source of truth) ─────────────
CREATE TABLE IF NOT EXISTS profile_preferences (
    key        TEXT PRIMARY KEY,
    value      TEXT,
    scope      TEXT NOT NULL DEFAULT 'private' CHECK (scope IN ('private', 'global')),
    updated_at TEXT NOT NULL
);

-- ── jobs domain (market scope = profile preference) ─────────────
CREATE TABLE IF NOT EXISTS job_companies (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    name          TEXT NOT NULL UNIQUE,
    cooling_until DATE,
    notes         TEXT,
    size_class    TEXT CHECK (size_class IS NULL OR size_class IN ('sm', 'mid', 'enterprise'))
);

CREATE TABLE IF NOT EXISTS automation_runs (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    date      TEXT NOT NULL,
    kind      TEXT NOT NULL CHECK (kind IN ('job_applications', 'job_email_scan', 'concurso_scan')),
    target    INTEGER,
    submitted  INTEGER NOT NULL DEFAULT 0,
    blocked   INTEGER NOT NULL DEFAULT 0,
    skipped   INTEGER NOT NULL DEFAULT 0,
    model     TEXT,
    summary   TEXT
);

CREATE TABLE IF NOT EXISTS job_applications (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    job_company_id    INTEGER REFERENCES job_companies(id),
    role              TEXT,
    location          TEXT,
    url               TEXT,
    url_hash          TEXT NOT NULL UNIQUE,
    source            TEXT,
    ats               TEXT,
    pack_dir          TEXT,
    status            TEXT NOT NULL DEFAULT 'prepared'
        CHECK (status IN ('prepared', 'submitted', 'blocked', 'skipped', 'rejected', 'interview', 'offer', 'withdrawn')),
    submitted_at      TEXT,
    automation_run_id INTEGER REFERENCES automation_runs(id),
    salary_answer     TEXT,
    evidence_path     TEXT,
    notes             TEXT
);

CREATE TABLE IF NOT EXISTS job_application_events (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    job_application_id INTEGER NOT NULL REFERENCES job_applications(id),
    at                 TEXT NOT NULL,
    kind               TEXT NOT NULL
        CHECK (kind IN ('submitted', 'status_change', 'email_in', 'email_out', 'blocked', 'note')),
    detail             TEXT
);

CREATE TABLE IF NOT EXISTS job_application_blocks (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    automation_run_id INTEGER REFERENCES automation_runs(id),
    url_hash          TEXT NOT NULL,
    reason            TEXT NOT NULL
        CHECK (reason IN ('captcha', 'email_code', 'dead_link', 'language', 'login_gate', 'stack_mismatch', 'other')),
    ats               TEXT,
    resolved          INTEGER NOT NULL DEFAULT 0 CHECK (resolved IN (0, 1))
);

CREATE TABLE IF NOT EXISTS job_sources (
    name         TEXT PRIMARY KEY,
    kind         TEXT NOT NULL CHECK (kind IN ('apply', 'discovery')),
    applications INTEGER NOT NULL DEFAULT 0,
    responses    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS job_application_emails (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    message_id         TEXT NOT NULL UNIQUE,
    at                 TEXT NOT NULL,
    from_addr          TEXT,
    company            TEXT,
    job_application_id INTEGER REFERENCES job_applications(id),
    kind               TEXT NOT NULL
        CHECK (kind IN ('interview_invite', 'recruiter_question', 'test', 'rejection', 'confirmation', 'other')),
    action_needed      INTEGER NOT NULL DEFAULT 0 CHECK (action_needed IN (0, 1)),
    approval_state     TEXT,
    archived           INTEGER NOT NULL DEFAULT 0 CHECK (archived IN (0, 1))
);

CREATE TABLE IF NOT EXISTS job_ats_lessons (
    id     INTEGER PRIMARY KEY AUTOINCREMENT,
    ats    TEXT NOT NULL,
    area   TEXT,
    lesson TEXT NOT NULL,
    hits   INTEGER NOT NULL DEFAULT 0
);

-- ── concursos domain (public exams; scope = profile preference) ─
CREATE TABLE IF NOT EXISTS concursos (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    orgao           TEXT NOT NULL,
    cargo           TEXT,
    banca           TEXT,
    salario_bruto   REAL,
    level           TEXT,
    modality        TEXT CHECK (modality IS NULL OR modality IN ('efetivo', 'clt', 'pss')),
    city            TEXT,
    state           TEXT,
    inscricao_open  DATE,
    inscricao_close DATE,
    prova_date      DATE,
    taxa            REAL,
    isencao_window  TEXT,
    isencao_done    INTEGER NOT NULL DEFAULT 0 CHECK (isencao_done IN (0, 1)),
    status          TEXT NOT NULL DEFAULT 'edital_previsto'
        CHECK (status IN ('edital_previsto', 'aberto', 'encerrado', 'resultado')),
    link            TEXT,
    notes           TEXT
);

CREATE TABLE IF NOT EXISTS concursos_actions (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    concurso_id INTEGER NOT NULL REFERENCES concursos(id),
    at          TEXT NOT NULL,
    kind        TEXT NOT NULL
        CHECK (kind IN ('inscrito', 'isencao_pedida', 'consulta_gabarito', 'recurso', 'reminder_sent')),
    detail      TEXT
);

-- ── cross-domain (serves both missions) ─────────────────────────
CREATE TABLE IF NOT EXISTS tracked_deadlines (
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    domain   TEXT NOT NULL CHECK (domain IN ('concurso', 'job_application', 'personal')),
    ref_id   INTEGER,
    title    TEXT NOT NULL,
    due_at   TEXT NOT NULL,
    done     INTEGER NOT NULL DEFAULT 0 CHECK (done IN (0, 1)),
    reminded INTEGER NOT NULL DEFAULT 0 CHECK (reminded IN (0, 1))
);

-- ── shared ──────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS audit_log (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    at      TEXT NOT NULL,
    actor   TEXT NOT NULL,
    command TEXT NOT NULL,
    detail  TEXT
);

-- ── indexes ─────────────────────────────────────────────────────
CREATE INDEX IF NOT EXISTS idx_job_application_events_at ON job_application_events(at);
CREATE INDEX IF NOT EXISTS idx_tracked_deadlines_due ON tracked_deadlines(due_at) WHERE done = 0;
CREATE INDEX IF NOT EXISTS idx_job_applications_status_submitted ON job_applications(status, submitted_at);
CREATE INDEX IF NOT EXISTS idx_concursos_inscricao_close ON concursos(inscricao_close);

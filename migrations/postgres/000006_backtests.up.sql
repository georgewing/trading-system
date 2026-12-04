BEGIN;

CREATE TABLE IF NOT EXISTS backtests (
    id          BIGSERIAL PRIMARY KEY,
    status      TEXT NOT NULL CHECK (status IN ('queued', 'running', 'done', 'failed')),
    strategy    TEXT NOT NULL,
    params      JSONB NOT NULL DEFAULT '{}'::jsonb,
    data_path   TEXT NOT NULL DEFAULT '',
    symbols     JSONB NOT NULL DEFAULT '[]'::jsonb,
    events      INTEGER NOT NULL DEFAULT 0,
    report      JSONB,
    error       TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at  TIMESTAMPTZ,
    finished_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_backtests_created_at
    ON backtests (created_at DESC);

CREATE INDEX IF NOT EXISTS idx_backtests_status
    ON backtests (status, created_at DESC);

COMMIT;

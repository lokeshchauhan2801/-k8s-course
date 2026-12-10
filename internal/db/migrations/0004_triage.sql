-- Milestone 4: background triage and AI drafts
ALTER TABLE tickets
    ADD COLUMN triage_status   TEXT NOT NULL DEFAULT 'pending'
               CHECK (triage_status IN ('pending', 'running', 'done', 'failed')),
    ADD COLUMN triage_error    TEXT,
    ADD COLUMN triage_attempts INT  NOT NULL DEFAULT 0;
-- The worker pool scans for unfinished work on start-up and periodically.
CREATE INDEX tickets_triage_idx ON tickets (triage_status, id)
    WHERE triage_status IN ('pending', 'running');

CREATE TABLE ai_drafts (
    id             BIGSERIAL PRIMARY KEY,
    ticket_id      BIGINT      NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    body           TEXT        NOT NULL,
    summary        TEXT        NOT NULL,
    category       TEXT        NOT NULL,
    priority       TEXT        NOT NULL,
    kb_article_ids BIGINT[]    NOT NULL DEFAULT '{}',
    model          TEXT        NOT NULL,
    steps          INT         NOT NULL DEFAULT 0,
    status         TEXT        NOT NULL DEFAULT 'pending'
                   CHECK (status IN ('pending', 'approved', 'rejected', 'superseded')),
    reviewer_id    BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    review_note    TEXT,
    message_id     BIGINT      REFERENCES messages (id) ON DELETE SET NULL,
    reviewed_at    TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ai_drafts_ticket_idx ON ai_drafts (ticket_id, created_at DESC);
CREATE INDEX ai_drafts_status_idx ON ai_drafts (status, created_at);
-- At most one draft per ticket waits for review.
CREATE UNIQUE INDEX ai_drafts_one_pending_idx ON ai_drafts (ticket_id) WHERE status = 'pending';

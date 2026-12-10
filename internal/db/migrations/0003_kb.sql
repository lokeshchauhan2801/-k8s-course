-- Milestone 3: knowledge base with full-text search
CREATE TABLE kb_articles (
    id         BIGSERIAL PRIMARY KEY,
    title      TEXT        NOT NULL,
    body       TEXT        NOT NULL,
    tags       TEXT[]      NOT NULL DEFAULT '{}',
    author_id  BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Title matches weigh more than body matches.
    search     TSVECTOR GENERATED ALWAYS AS (
                   setweight(to_tsvector('english', coalesce(title, '')), 'A') ||
                   setweight(to_tsvector('english', coalesce(body, '')), 'B')
               ) STORED
);
CREATE INDEX kb_articles_search_idx ON kb_articles USING GIN (search);

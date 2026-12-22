-- Locally saved copies of mapped Pelican showcase works. The response body is
-- independent from the settings JSON and remains available between sync rounds.
CREATE TABLE IF NOT EXISTS pelican_external_showcase_items (
    revision          TEXT        NOT NULL,
    external_group_id BIGINT      NOT NULL,
    external_item_id  BIGINT      NOT NULL,
    local_group_id    BIGINT      NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    model_id          TEXT        NOT NULL DEFAULT '',
    reasoning_effort  TEXT        NOT NULL DEFAULT '',
    latency_ms        BIGINT      NOT NULL DEFAULT 0,
    generated_at      TIMESTAMPTZ NOT NULL,
    response_text     TEXT        NOT NULL,
    PRIMARY KEY (revision, external_group_id, external_item_id)
);
CREATE INDEX IF NOT EXISTS idx_pelican_external_showcase_local_generated
    ON pelican_external_showcase_items (revision, local_group_id, generated_at DESC, external_item_id DESC);

CREATE TABLE IF NOT EXISTS pelican_external_showcase_sync_state (
    id         SMALLINT PRIMARY KEY CHECK (id = 1),
    revision   TEXT        NOT NULL,
    synced_at  TIMESTAMPTZ NOT NULL
);

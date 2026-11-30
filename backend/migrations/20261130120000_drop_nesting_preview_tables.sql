-- +goose Up
DROP TABLE nesting_preview_operations;
DROP TABLE nesting_previews;

-- +goose Down
-- Restores the original structure only. Deleted data cannot be recovered.
CREATE TABLE nesting_previews (
    id UUID PRIMARY KEY,
    operation_key UUID,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    project_id BIGINT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    project_surface_id BIGINT NOT NULL REFERENCES project_surfaces(id) ON DELETE CASCADE,
    payload JSONB NOT NULL CHECK (octet_length(payload::text) <= 8388608),
    saved_result JSONB CHECK (saved_result IS NULL OR octet_length(saved_result::text) <= 16777216),
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX nesting_previews_operation ON nesting_previews(user_id,project_surface_id,operation_key) WHERE operation_key IS NOT NULL;
CREATE INDEX nesting_previews_expiry ON nesting_previews(expires_at);
CREATE INDEX nesting_previews_user_expiry ON nesting_previews(user_id, expires_at);


CREATE TABLE nesting_preview_operations (
 project_surface_id BIGINT NOT NULL REFERENCES project_surfaces(id) ON DELETE CASCADE,
 operation_key UUID NOT NULL,
 request_hash BYTEA NOT NULL CHECK(octet_length(request_hash)=32),
 response JSONB NOT NULL CHECK(octet_length(response::text)<=16777216),
 state TEXT NOT NULL CHECK(state IN ('running','completed','failed')),
 lease_token UUID NOT NULL,
 lease_expires_at TIMESTAMPTZ NOT NULL,
 cancel_requested BOOLEAN NOT NULL DEFAULT FALSE,
 PRIMARY KEY(project_surface_id,operation_key)
);
CREATE INDEX nesting_preview_operations_running_expiry ON nesting_preview_operations(lease_expires_at) WHERE state='running';

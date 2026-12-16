-- +goose Up
-- A history of who did what. It must never hold personal data: only IDs and an
-- action name. No file names, no e-mail addresses, no document content.
CREATE TABLE audit_log (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- Deleting a tenant deletes its history too. It has no personal data, and it
    -- is the same rule as for the tenant's documents.
    tenant_id UUID NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    -- NULL for actions done by the system (for example, a worker), and after
    -- the user was deleted. The history stays, the person is forgotten.
    user_id UUID REFERENCES users (id) ON DELETE
    SET NULL,
        -- "resource.verb", for example "document.upload". The exact names live in
        -- the Go code, so a new action does not need a migration.
        action TEXT NOT NULL,
        -- The thing the action was about (for example, a document id). It has no
        -- foreign key on purpose: "document.delete" must outlive the document.
        target_id UUID,
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

        CONSTRAINT audit_log_action_format CHECK (
            action ~ '^[a-z_]+\.[a-z_]+$'
            AND char_length(action) <= 64
        )
);

-- For "show the latest actions of my tenant".
CREATE INDEX audit_log_tenant_created_idx ON audit_log (tenant_id, created_at DESC, id DESC);

-- +goose Down
DROP TABLE IF EXISTS audit_log;
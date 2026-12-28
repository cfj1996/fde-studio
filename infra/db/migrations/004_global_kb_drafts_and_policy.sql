-- 004_global_kb_drafts_and_policy.sql
-- Feature: 004-studio-map-workbench
-- Idempotent migration upgrading rule_documents & rule_document_revisions to tenant-isolated
-- composite primary keys (tenant_id, doc_id) and adding rule_document_drafts for D2 governance.

-- 1. Ensure rule_documents exists (for environments initialized solely from infra/db/migrations/001..003).
CREATE TABLE IF NOT EXISTS rule_documents (
    tenant_id            TEXT NOT NULL DEFAULT 'default',
    doc_id               TEXT NOT NULL,
    scope                TEXT NOT NULL DEFAULT 'global' CHECK (scope IN ('global', 'pack')),
    category             TEXT NOT NULL DEFAULT 'general',
    override_policy      TEXT NOT NULL DEFAULT 'overridable' CHECK (override_policy IN ('locked', 'overridable')),
    title                TEXT NOT NULL DEFAULT '',
    revision             INTEGER NOT NULL DEFAULT 1,
    content              TEXT NOT NULL DEFAULT '',
    required_permissions JSONB NOT NULL DEFAULT '{}'::jsonb,
    data_scopes          JSONB NOT NULL DEFAULT '[]'::jsonb,
    linked_entities      JSONB NOT NULL DEFAULT '[]'::jsonb,
    linked_capabilities  JSONB NOT NULL DEFAULT '[]'::jsonb,
    anchors              JSONB NOT NULL DEFAULT '[]'::jsonb,
    source_pack_id       TEXT NOT NULL DEFAULT '',
    updated_by           TEXT NOT NULL DEFAULT '',
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    search_tsv           TSVECTOR GENERATED ALWAYS AS (
        to_tsvector('simple', coalesce(title, '') || ' ' || coalesce(content, ''))
    ) STORED,
    PRIMARY KEY (tenant_id, doc_id)
);

-- 2. Ensure rule_document_revisions exists.
CREATE TABLE IF NOT EXISTS rule_document_revisions (
    tenant_id            TEXT NOT NULL DEFAULT 'default',
    doc_id               TEXT NOT NULL,
    revision             INTEGER NOT NULL,
    title                TEXT NOT NULL DEFAULT '',
    content              TEXT NOT NULL DEFAULT '',
    required_permissions JSONB NOT NULL DEFAULT '{}'::jsonb,
    data_scopes          JSONB NOT NULL DEFAULT '[]'::jsonb,
    linked_entities      JSONB NOT NULL DEFAULT '[]'::jsonb,
    linked_capabilities  JSONB NOT NULL DEFAULT '[]'::jsonb,
    anchors              JSONB NOT NULL DEFAULT '[]'::jsonb,
    source               TEXT NOT NULL DEFAULT 'online_hot_edit',
    change_note          TEXT NOT NULL DEFAULT '',
    updated_by           TEXT NOT NULL DEFAULT '',
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, doc_id, revision),
    CONSTRAINT fk_rule_document_revisions_doc
        FOREIGN KEY (tenant_id, doc_id)
        REFERENCES rule_documents(tenant_id, doc_id)
        ON DELETE CASCADE
);

-- 3. Idempotently add new multi-tenant / policy columns when upgrading pre-004 rule_documents tables.
ALTER TABLE rule_documents ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE rule_documents ADD COLUMN IF NOT EXISTS scope TEXT NOT NULL DEFAULT 'global';
ALTER TABLE rule_documents ADD COLUMN IF NOT EXISTS category TEXT NOT NULL DEFAULT 'general';
ALTER TABLE rule_documents ADD COLUMN IF NOT EXISTS override_policy TEXT NOT NULL DEFAULT 'overridable';
ALTER TABLE rule_document_revisions ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';

-- 4. Idempotently enforce CHECK constraints and upgrade single-column PK/FK to composite (tenant_id, doc_id).
DO $$
DECLARE
    doc_pk_cols TEXT;
    rev_pk_cols TEXT;
    pk_name     TEXT;
    fk_rec      RECORD;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conrelid = 'rule_documents'::regclass
           AND conname = 'chk_rule_documents_scope'
    ) THEN
        ALTER TABLE rule_documents
            ADD CONSTRAINT chk_rule_documents_scope
            CHECK (scope IN ('global', 'pack'));
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conrelid = 'rule_documents'::regclass
           AND conname = 'chk_rule_documents_override_policy'
    ) THEN
        ALTER TABLE rule_documents
            ADD CONSTRAINT chk_rule_documents_override_policy
            CHECK (override_policy IN ('locked', 'overridable'));
    END IF;

    SELECT string_agg(a.attname, ',' ORDER BY u.ord)
      INTO doc_pk_cols
      FROM pg_constraint c
      CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS u(attnum, ord)
      JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = u.attnum
     WHERE c.conrelid = 'rule_documents'::regclass AND c.contype = 'p';

    IF doc_pk_cols IS DISTINCT FROM 'tenant_id,doc_id' THEN
        FOR fk_rec IN
            SELECT conname FROM pg_constraint
             WHERE conrelid = 'rule_document_revisions'::regclass
               AND confrelid = 'rule_documents'::regclass
               AND contype = 'f'
        LOOP
            EXECUTE format('ALTER TABLE rule_document_revisions DROP CONSTRAINT IF EXISTS %I', fk_rec.conname);
        END LOOP;

        SELECT conname INTO pk_name
          FROM pg_constraint
         WHERE conrelid = 'rule_documents'::regclass AND contype = 'p'
         LIMIT 1;
        IF pk_name IS NOT NULL THEN
            EXECUTE format('ALTER TABLE rule_documents DROP CONSTRAINT %I', pk_name);
        END IF;

        ALTER TABLE rule_documents ADD CONSTRAINT rule_documents_pkey PRIMARY KEY (tenant_id, doc_id);
    END IF;

    SELECT string_agg(a.attname, ',' ORDER BY u.ord)
      INTO rev_pk_cols
      FROM pg_constraint c
      CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS u(attnum, ord)
      JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = u.attnum
     WHERE c.conrelid = 'rule_document_revisions'::regclass AND c.contype = 'p';

    IF rev_pk_cols IS DISTINCT FROM 'tenant_id,doc_id,revision' THEN
        SELECT conname INTO pk_name
          FROM pg_constraint
         WHERE conrelid = 'rule_document_revisions'::regclass AND contype = 'p'
         LIMIT 1;
        IF pk_name IS NOT NULL THEN
            EXECUTE format('ALTER TABLE rule_document_revisions DROP CONSTRAINT %I', pk_name);
        END IF;

        ALTER TABLE rule_document_revisions ADD CONSTRAINT rule_document_revisions_pkey PRIMARY KEY (tenant_id, doc_id, revision);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conrelid = 'rule_document_revisions'::regclass
           AND conname = 'fk_rule_document_revisions_doc'
           AND contype = 'f'
    ) THEN
        FOR fk_rec IN
            SELECT conname FROM pg_constraint
             WHERE conrelid = 'rule_document_revisions'::regclass
               AND confrelid = 'rule_documents'::regclass
               AND contype = 'f'
        LOOP
            EXECUTE format('ALTER TABLE rule_document_revisions DROP CONSTRAINT IF EXISTS %I', fk_rec.conname);
        END LOOP;

        ALTER TABLE rule_document_revisions
            ADD CONSTRAINT fk_rule_document_revisions_doc
            FOREIGN KEY (tenant_id, doc_id)
            REFERENCES rule_documents(tenant_id, doc_id)
            ON DELETE CASCADE;
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_rule_documents_search_tsv ON rule_documents USING GIN (search_tsv);
CREATE INDEX IF NOT EXISTS idx_rule_documents_entities ON rule_documents USING GIN (linked_entities);
CREATE INDEX IF NOT EXISTS idx_rule_documents_capabilities ON rule_documents USING GIN (linked_capabilities);
CREATE INDEX IF NOT EXISTS idx_rule_documents_tenant_scope_cat ON rule_documents (tenant_id, scope, category);

-- 5. Company Global Knowledge Drafts (fde_developer submits draft; tenant_admin/operator approves or rejects).
CREATE TABLE IF NOT EXISTS rule_document_drafts (
    draft_id             TEXT PRIMARY KEY,
    tenant_id            TEXT NOT NULL,
    doc_id               TEXT NOT NULL,
    base_revision        INTEGER NOT NULL DEFAULT 0,
    title                TEXT NOT NULL,
    category             TEXT NOT NULL DEFAULT 'general',
    override_policy      TEXT NOT NULL DEFAULT 'overridable' CHECK (override_policy IN ('locked', 'overridable')),
    content              TEXT NOT NULL,
    required_permissions JSONB NOT NULL,
    data_scopes          JSONB NOT NULL DEFAULT '[]'::jsonb,
    linked_entities      JSONB NOT NULL DEFAULT '[]'::jsonb,
    linked_capabilities  JSONB NOT NULL DEFAULT '[]'::jsonb,
    change_note          TEXT NOT NULL DEFAULT '',
    status               TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    submitted_by         TEXT NOT NULL,
    submitted_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    reviewed_by          TEXT,
    reviewed_at          TIMESTAMPTZ,
    review_comment       TEXT
);

CREATE INDEX IF NOT EXISTS idx_rule_document_drafts_tenant_status
    ON rule_document_drafts (tenant_id, status, submitted_at DESC);
CREATE INDEX IF NOT EXISTS idx_rule_document_drafts_tenant_doc
    ON rule_document_drafts (tenant_id, doc_id);

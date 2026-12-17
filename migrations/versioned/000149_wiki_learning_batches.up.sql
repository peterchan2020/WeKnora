-- The relation calls of a learning graph build, kept as each is answered: what
-- each page teaches is kept on the page itself (wiki_pages.page_metadata, under
-- "learning"), and a build that is cut short — by its task's deadline, or by a
-- model that stopped answering — goes on from the calls already answered
-- instead of asking everything again. The key is what a call was shown, so a
-- call stands for as long as the pages it was shown have not changed.
--
-- SQLite twin: sqlite/000064_wiki_learning_batches.

CREATE TABLE IF NOT EXISTS wiki_learning_batches (
    knowledge_base_id VARCHAR(36) NOT NULL,
    batch_key VARCHAR(64) NOT NULL,
    tenant_id BIGINT NOT NULL,
    pages JSONB NOT NULL DEFAULT '[]',
    candidates JSONB NOT NULL DEFAULT '[]',
    relations JSONB NOT NULL DEFAULT '[]',
    answered BOOLEAN NOT NULL DEFAULT FALSE,
    calls INTEGER NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (knowledge_base_id, batch_key)
);

CREATE INDEX IF NOT EXISTS idx_wiki_learning_batches_tenant
    ON wiki_learning_batches (tenant_id);

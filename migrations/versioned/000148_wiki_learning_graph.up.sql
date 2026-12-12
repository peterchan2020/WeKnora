-- A knowledge base's learning graph. Each page keeps what it teaches in its
-- own metadata (wiki_pages.page_metadata, under "learning"); what is kept here
-- is what stands between the pages, and whether that is up to date with them.
--
-- A relation reads source → target. "requires" says source cannot be learned
-- before target is; weight is how firmly the relation was held to when it was
-- labelled, and origin and status say by whom, and whether a person has
-- confirmed it. A build replaces the relations a model wrote and leaves a
-- person's alone.
--
-- SQLite twin: sqlite/000058_wiki_learning_graph.

CREATE TABLE IF NOT EXISTS wiki_page_relations (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    source_slug VARCHAR(255) NOT NULL,
    target_slug VARCHAR(255) NOT NULL,
    relation VARCHAR(32) NOT NULL,
    weight DOUBLE PRECISION NOT NULL DEFAULT 0,
    rationale TEXT NOT NULL DEFAULT '',
    origin VARCHAR(16) NOT NULL DEFAULT 'llm',
    status VARCHAR(16) NOT NULL DEFAULT 'proposed',
    source_version INTEGER NOT NULL DEFAULT 0,
    target_version INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_wiki_page_relations_edge
    ON wiki_page_relations (knowledge_base_id, source_slug, target_slug, relation);

CREATE INDEX IF NOT EXISTS idx_wiki_page_relations_tenant
    ON wiki_page_relations (tenant_id);

-- One row per knowledge base: what its learning graph was last built as. The
-- fingerprint is what the pages were when it was built, so a page added,
-- rewritten or annotated since is a graph to build again.
CREATE TABLE IF NOT EXISTS wiki_learning_graphs (
    knowledge_base_id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT '',
    fingerprint VARCHAR(64) NOT NULL DEFAULT '',
    stats JSONB NOT NULL DEFAULT '{}',
    error TEXT NOT NULL DEFAULT '',
    built_at TIMESTAMPTZ,
    errored_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

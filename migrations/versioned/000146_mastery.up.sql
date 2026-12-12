-- Mastery paths. A path is one learner's route through a knowledge base:
-- the route and the learner's progress on it as one aggregate document, the
-- chat sessions bound to it, and the questions posed on it with their answer
-- keys. The aggregate is read and written whole under a row lock, with the
-- revision as the fallback fence, so its JSON stays text: nothing queries
-- inside it, and text round-trips the engine's numbers exactly.
--
-- SQLite twin: sqlite/000056_mastery.

CREATE TABLE IF NOT EXISTS mastery_paths (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    user_id VARCHAR(64) NOT NULL,
    knowledge_base_id VARCHAR(64) NOT NULL,
    name VARCHAR(255) NOT NULL DEFAULT '',
    goal TEXT NOT NULL DEFAULT '',
    -- The route's one-sentence summary, as it was designed.
    description TEXT NOT NULL DEFAULT '',
    status VARCHAR(16) NOT NULL,
    revision BIGINT NOT NULL DEFAULT 0,
    state TEXT NOT NULL,
    -- The explanations a clarification request is still waiting to have
    -- completed, by session. They belong to the path, not to one session:
    -- whichever session moves the path on cancels them.
    pending_explanations TEXT NOT NULL DEFAULT '[]',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_mastery_paths_owner ON mastery_paths(tenant_id, user_id, status);

-- A chat session is bound to at most one path.
CREATE TABLE IF NOT EXISTS mastery_path_sessions (
    session_id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    user_id VARCHAR(64) NOT NULL,
    path_id VARCHAR(36) NOT NULL,
    mode VARCHAR(16) NOT NULL DEFAULT 'study',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_mastery_path_sessions_path ON mastery_path_sessions(path_id);

-- One open question per path: a posed question blocks another until it is
-- graded or abandoned, which is what keeps the mastery gate honest. The
-- document carries the answer key, so it is never sent to the learner. A
-- question's id is the tutor's own for that path, so it is only unique
-- within the path: the key is the pair.
CREATE TABLE IF NOT EXISTS mastery_interactions (
    path_id VARCHAR(36) NOT NULL,
    interaction_id VARCHAR(64) NOT NULL,
    tenant_id BIGINT NOT NULL,
    status VARCHAR(16) NOT NULL,
    session_id VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    doc TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (path_id, interaction_id)
);
CREATE INDEX IF NOT EXISTS idx_mastery_interactions_path ON mastery_interactions(path_id, created_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_mastery_interactions_open
    ON mastery_interactions(path_id) WHERE status IN ('registered', 'awaiting_input', 'answered');

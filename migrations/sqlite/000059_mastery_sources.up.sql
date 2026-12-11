-- A mastery path is designed from whatever the learner bound to the
-- conversation: knowledge bases, single documents, uploaded files or images.
-- The materials are kept as one JSON list of {kind, id, label}. Rows that
-- predate the list are read back as the one knowledge base they were built on,
-- so the column starts out filled from it. knowledge_base_id stays as the first
-- knowledge base among the sources — empty for a path designed from files
-- alone — for readers that know of a single base.
--
-- An upload is a temporary document and is gone days later, while its route is
-- revised and studied for weeks: what the uploads said when the route was
-- designed is kept beside the list, as a JSON list of {name, content}.
--
-- PostgreSQL twin: versioned/000144_mastery_sources.

ALTER TABLE mastery_paths ADD COLUMN sources TEXT NOT NULL DEFAULT '[]';
ALTER TABLE mastery_paths ADD COLUMN passages TEXT NOT NULL DEFAULT '[]';

UPDATE mastery_paths
SET sources = '[{"kind":"knowledge_base","id":"' || knowledge_base_id || '","label":""}]'
WHERE knowledge_base_id <> '';

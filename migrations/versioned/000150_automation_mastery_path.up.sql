-- The mastery path whose spaced-repetition reviews an automation runs.
ALTER TABLE automations ADD COLUMN mastery_path_id VARCHAR(36) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_automations_mastery_path
    ON automations(tenant_id, owner_user_id, mastery_path_id);

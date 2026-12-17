-- Owner opt-in for each shared project. NULL grants no account access.
ALTER TABLE runners ADD COLUMN codex_login_project_ids JSON NULL;

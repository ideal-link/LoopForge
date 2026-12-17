CREATE TABLE IF NOT EXISTS platform_codex_grants (
 owner_id BIGINT NOT NULL,
 project_id VARCHAR(191) NOT NULL,
 PRIMARY KEY (owner_id,project_id)
);

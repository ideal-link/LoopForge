CREATE TABLE IF NOT EXISTS project_assets (
  id CHAR(32) PRIMARY KEY, project_id VARCHAR(64) NOT NULL, owner_id BIGINT NOT NULL,
  source VARCHAR(16) NOT NULL, source_id VARCHAR(64) NOT NULL, issue_id VARCHAR(64) NOT NULL,
  node_id VARCHAR(64) NOT NULL, model VARCHAR(191) NOT NULL, author VARCHAR(191) NOT NULL,
  name VARCHAR(255) NOT NULL, family CHAR(32) NOT NULL, revision INT NOT NULL,
  status VARCHAR(16) NOT NULL, size BIGINT NOT NULL, digest CHAR(64) NOT NULL,
  cloud BOOLEAN NOT NULL DEFAULT FALSE, created_at DATETIME(3) NOT NULL, expires_at DATETIME(3) NULL,
  reviewer VARCHAR(191) NOT NULL,
  KEY idx_project_assets(project_id), UNIQUE KEY idx_asset_revision(family,revision),
  KEY idx_project_assets_expires_at(expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

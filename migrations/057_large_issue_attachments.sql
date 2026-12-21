-- Allow a single attachment to use the existing per-issue aggregate limit.
ALTER TABLE issue_attachments MODIFY COLUMN data LONGBLOB;
ALTER TABLE issue_images MODIFY COLUMN data LONGBLOB;
ALTER TABLE run_issue_assets MODIFY COLUMN data LONGBLOB;

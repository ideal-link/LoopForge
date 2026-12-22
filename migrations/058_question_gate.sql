CREATE TABLE IF NOT EXISTS question_policies (
 project_id varchar(64) NOT NULL PRIMARY KEY,
 enabled boolean NOT NULL DEFAULT FALSE,
 reviewer_id bigint NOT NULL DEFAULT 0
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS question_reviews (
 id varchar(64) NOT NULL PRIMARY KEY,
 project_id varchar(64) NOT NULL,
 session_id varchar(64) NOT NULL,
 actor_id bigint NOT NULL,
 actor_name varchar(255) NOT NULL,
 text_hash varchar(64) NOT NULL,
 digest varchar(64) NOT NULL,
 question text NOT NULL,
 risk varchar(16) NOT NULL,
 reason text NOT NULL,
 status varchar(16) NOT NULL,
 created_at datetime(3) NOT NULL,
 decided_at datetime(3) NULL,
 decided_by bigint NOT NULL DEFAULT 0,
 note text NOT NULL,
 INDEX idx_question_pending(status, project_id),
 INDEX idx_question_session(project_id, session_id, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

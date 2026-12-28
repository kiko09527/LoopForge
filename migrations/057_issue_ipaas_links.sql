CREATE TABLE IF NOT EXISTS issue_ipaas_links (
 project_id VARCHAR(64) NOT NULL, issue_id VARCHAR(64) NOT NULL, repository_id VARCHAR(64) NOT NULL,
 task_id BIGINT, branch_id BIGINT, branch VARCHAR(255), keyword VARCHAR(128),
 service VARCHAR(128), state VARCHAR(16), created_at DATETIME(3), updated_at DATETIME(3),
 PRIMARY KEY (project_id,issue_id,repository_id), KEY idx_ipaas_issue (issue_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

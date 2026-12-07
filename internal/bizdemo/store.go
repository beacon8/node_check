package bizdemo

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

func OpenStore(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("sqlite 路径不能为空")
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		dir := filepath.Dir(path)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, err
			}
		}
	}
	dsn := path
	if !strings.HasPrefix(dsn, "file:") {
		dsn = "file:" + dsn
	}
	if !strings.Contains(dsn, "_pragma=") {
		dsn += "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	store := &Store{db: db}
	if err = store.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS users (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	role TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS agents (
	id TEXT PRIMARY KEY,
	agent_key TEXT NOT NULL UNIQUE,
	display_name TEXT NOT NULL,
	region TEXT NOT NULL,
	api_url TEXT NOT NULL,
	token TEXT NOT NULL,
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	last_check_at TEXT,
	last_check_ok INTEGER,
	last_ok_at TEXT,
	last_error TEXT NOT NULL DEFAULT '',
	last_error_at TEXT
);
CREATE TABLE IF NOT EXISTS jobs (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id),
	agent_row_id TEXT NOT NULL REFERENCES agents(id),
	agent_job_id TEXT NOT NULL,
	mode TEXT NOT NULL,
	concurrency INTEGER NOT NULL,
	total INTEGER NOT NULL,
	completed INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL,
	agent_error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	last_synced_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_jobs_user ON jobs(user_id, created_at);
CREATE INDEX IF NOT EXISTS idx_jobs_agent ON jobs(agent_row_id, created_at);
CREATE TABLE IF NOT EXISTS agent_capabilities (
	agent_id TEXT PRIMARY KEY REFERENCES agents(id) ON DELETE CASCADE,
	payload TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS partner_apps (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1,
	rate_limit_per_minute INTEGER NOT NULL DEFAULT 60,
	max_in_flight INTEGER NOT NULL DEFAULT 3,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS partner_keys (
	id TEXT PRIMARY KEY,
	app_id TEXT NOT NULL REFERENCES partner_apps(id) ON DELETE CASCADE,
	key_hash TEXT NOT NULL,
	prefix TEXT NOT NULL,
	created_at TEXT NOT NULL,
	revoked_at TEXT,
	last_used_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_partner_keys_app ON partner_keys(app_id, created_at);
CREATE TABLE IF NOT EXISTS partner_checks (
	id TEXT PRIMARY KEY,
	app_id TEXT NOT NULL REFERENCES partner_apps(id) ON DELETE CASCADE,
	idempotency_key TEXT,
	request_hash TEXT NOT NULL DEFAULT '',
	mode TEXT NOT NULL,
	concurrency INTEGER NOT NULL,
	total INTEGER NOT NULL,
	completed INTEGER NOT NULL DEFAULT 0,
	ok_items INTEGER NOT NULL DEFAULT 0,
	failed_items INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL,
	error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	started_at TEXT,
	finished_at TEXT
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_partner_checks_idem ON partner_checks(app_id, idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_partner_checks_app ON partner_checks(app_id, created_at);
CREATE INDEX IF NOT EXISTS idx_partner_checks_status ON partner_checks(status);
CREATE TABLE IF NOT EXISTS partner_children (
	id TEXT PRIMARY KEY,
	check_id TEXT NOT NULL REFERENCES partner_checks(id) ON DELETE CASCADE,
	agent_row_id TEXT NOT NULL,
	agent_key TEXT NOT NULL,
	region TEXT NOT NULL,
	agent_name TEXT NOT NULL DEFAULT '',
	agent_job_id TEXT NOT NULL DEFAULT '',
	dispatch_key TEXT NOT NULL,
	batch_size INTEGER NOT NULL,
	status TEXT NOT NULL,
	error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	finished_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_partner_children_check ON partner_children(check_id, created_at);
CREATE TABLE IF NOT EXISTS partner_items (
	check_id TEXT NOT NULL REFERENCES partner_checks(id) ON DELETE CASCADE,
	idx INTEGER NOT NULL,
	child_id TEXT NOT NULL DEFAULT '',
	child_index INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL,
	result TEXT,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (check_id, idx)
);
CREATE INDEX IF NOT EXISTS idx_partner_items_child ON partner_items(check_id, child_id);
`
	_, err := s.db.Exec(schema)
	return err
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// SeedDemoUsers 创建仅用于示例的演示用户；真实系统必须使用已有登录体系。
func (s *Store) SeedDemoUsers() error {
	_, err := s.db.Exec(`
INSERT OR IGNORE INTO users (id, name, role) VALUES
	('u_alice', 'Alice（演示用户）', 'user'),
	('u_bob', 'Bob（演示用户）', 'user'),
	('admin', '管理员（演示）', 'admin')`)
	return err
}

func storeTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func parseStoreTime(text string) time.Time {
	parsed, _ := time.Parse(time.RFC3339Nano, text)
	return parsed
}

func nullTime(value sql.NullString) *time.Time {
	if !value.Valid {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value.String)
	if err != nil {
		return nil
	}
	return &parsed
}

func nullBool(value sql.NullBool) *bool {
	if !value.Valid {
		return nil
	}
	result := value.Bool
	return &result
}

func (s *Store) User(id string) (*User, error) {
	var user User
	err := s.db.QueryRow(`SELECT id, name, role FROM users WHERE id = ?`, id).Scan(&user.ID, &user.Name, &user.Role)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *Store) ListUsers() ([]User, error) {
	rows, err := s.db.Query(`SELECT id, name, role FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := make([]User, 0)
	for rows.Next() {
		var user User
		if err = rows.Scan(&user.ID, &user.Name, &user.Role); err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (s *Store) CreateAgent(agent *Agent) error {
	enabled := 0
	if agent.Enabled {
		enabled = 1
	}
	_, err := s.db.Exec(`
INSERT INTO agents (id, agent_key, display_name, region, api_url, token, enabled, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		agent.ID, agent.AgentKey, agent.DisplayName, agent.Region, agent.APIURL, agent.Token, enabled,
		storeTime(agent.CreatedAt), storeTime(agent.UpdatedAt))
	if err != nil {
		return err
	}
	return nil
}

func (s *Store) UpdateAgent(agent *Agent) error {
	_, err := s.db.Exec(`
UPDATE agents SET display_name = ?, region = ?, api_url = ?, token = ?, updated_at = ? WHERE id = ?`,
		agent.DisplayName, agent.Region, agent.APIURL, agent.Token, storeTime(agent.UpdatedAt), agent.ID)
	return err
}

func (s *Store) SetAgentEnabled(id string, enabled bool) error {
	flag := 0
	if enabled {
		flag = 1
	}
	_, err := s.db.Exec(`UPDATE agents SET enabled = ?, updated_at = ? WHERE id = ?`, flag, storeTime(time.Now().UTC()), id)
	return err
}

func (s *Store) Agent(id string) (*Agent, error) {
	row := s.db.QueryRow(`
SELECT id, agent_key, display_name, region, api_url, token, enabled,
       created_at, updated_at, last_check_at, last_check_ok, last_ok_at, last_error, last_error_at
FROM agents WHERE id = ?`, id)
	return scanAgent(row)
}

func (s *Store) AgentByKey(key string) (*Agent, error) {
	row := s.db.QueryRow(`
SELECT id, agent_key, display_name, region, api_url, token, enabled,
       created_at, updated_at, last_check_at, last_check_ok, last_ok_at, last_error, last_error_at
FROM agents WHERE agent_key = ?`, key)
	return scanAgent(row)
}

func scanAgent(row *sql.Row) (*Agent, error) {
	var (
		agent                 Agent
		enabled               int
		createdAt, updatedAt  string
		lastCheckAt, lastOKAt sql.NullString
		lastCheckOK           sql.NullBool
		lastError             string
		lastErrorAt           sql.NullString
	)
	err := row.Scan(&agent.ID, &agent.AgentKey, &agent.DisplayName, &agent.Region, &agent.APIURL, &agent.Token, &enabled,
		&createdAt, &updatedAt, &lastCheckAt, &lastCheckOK, &lastOKAt, &lastError, &lastErrorAt)
	if err != nil {
		return nil, err
	}
	agent.Enabled = enabled == 1
	agent.CreatedAt = parseStoreTime(createdAt)
	agent.UpdatedAt = parseStoreTime(updatedAt)
	agent.LastCheckAt = nullTime(lastCheckAt)
	agent.LastCheckOK = nullBool(lastCheckOK)
	agent.LastOKAt = nullTime(lastOKAt)
	agent.LastError = lastError
	agent.LastErrorAt = nullTime(lastErrorAt)
	return &agent, nil
}

func (s *Store) ListAgents() ([]Agent, error) {
	rows, err := s.db.Query(`
SELECT id, agent_key, display_name, region, api_url, token, enabled,
       created_at, updated_at, last_check_at, last_check_ok, last_ok_at, last_error, last_error_at
FROM agents ORDER BY region, display_name, agent_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	agents := make([]Agent, 0)
	for rows.Next() {
		var (
			agent                 Agent
			enabled               int
			createdAt, updatedAt  string
			lastCheckAt, lastOKAt sql.NullString
			lastCheckOK           sql.NullBool
			lastError             string
			lastErrorAt           sql.NullString
		)
		if err = rows.Scan(&agent.ID, &agent.AgentKey, &agent.DisplayName, &agent.Region, &agent.APIURL, &agent.Token, &enabled,
			&createdAt, &updatedAt, &lastCheckAt, &lastCheckOK, &lastOKAt, &lastError, &lastErrorAt); err != nil {
			return nil, err
		}
		agent.Enabled = enabled == 1
		agent.CreatedAt = parseStoreTime(createdAt)
		agent.UpdatedAt = parseStoreTime(updatedAt)
		agent.LastCheckAt = nullTime(lastCheckAt)
		agent.LastCheckOK = nullBool(lastCheckOK)
		agent.LastOKAt = nullTime(lastOKAt)
		agent.LastError = lastError
		agent.LastErrorAt = nullTime(lastErrorAt)
		agents = append(agents, agent)
	}
	return agents, rows.Err()
}

// MarkAgentContact 记录一次连接检查/调用结果。成功会更新最近成功联系时间。
func (s *Store) MarkAgentContact(id string, ok bool, errText string, now time.Time) error {
	if ok {
		_, err := s.db.Exec(`UPDATE agents SET last_check_at = ?, last_check_ok = 1, last_ok_at = ?, last_error = '', last_error_at = NULL WHERE id = ?`,
			storeTime(now), storeTime(now), id)
		return err
	}
	_, err := s.db.Exec(`UPDATE agents SET last_check_at = ?, last_check_ok = 0, last_error = ?, last_error_at = ? WHERE id = ?`,
		storeTime(now), errText, storeTime(now), id)
	return err
}

func (s *Store) CreateJob(job *Job) error {
	_, err := s.db.Exec(`
INSERT INTO jobs (id, user_id, agent_row_id, agent_job_id, mode, concurrency, total, completed, status, agent_error, created_at, updated_at, last_synced_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		job.ID, job.UserID, job.AgentRowID, job.AgentJobID, job.Mode, job.Concurrency, job.Total, job.Completed, job.Status, job.AgentError,
		storeTime(job.CreatedAt), storeTime(job.UpdatedAt), optionalTime(job.LastSyncedAt))
	return err
}

func optionalTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return storeTime(*value)
}

func (s *Store) UpdateJobProgress(id string, total, completed int, status string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE jobs SET total = ?, completed = ?, status = ?, agent_error = '', updated_at = ?, last_synced_at = ? WHERE id = ?`,
		total, completed, status, storeTime(now), storeTime(now), id)
	return err
}

func (s *Store) UpdateJobError(id, message string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE jobs SET agent_error = ?, updated_at = ? WHERE id = ?`, message, storeTime(now), id)
	return err
}

func (s *Store) Job(id string) (*Job, error) {
	row := s.db.QueryRow(`
SELECT id, user_id, agent_row_id, agent_job_id, mode, concurrency, total, completed, status, agent_error, created_at, updated_at, last_synced_at
FROM jobs WHERE id = ?`, id)
	var (
		job                  Job
		createdAt, updatedAt string
		lastSyncedAt         sql.NullString
	)
	if err := row.Scan(&job.ID, &job.UserID, &job.AgentRowID, &job.AgentJobID, &job.Mode, &job.Concurrency,
		&job.Total, &job.Completed, &job.Status, &job.AgentError, &createdAt, &updatedAt, &lastSyncedAt); err != nil {
		return nil, err
	}
	job.CreatedAt = parseStoreTime(createdAt)
	job.UpdatedAt = parseStoreTime(updatedAt)
	job.LastSyncedAt = nullTime(lastSyncedAt)
	return &job, nil
}

type JobFilter struct {
	UserID     string
	AgentRowID string
	Limit      int
	Offset     int
}

func (s *Store) ListJobs(filter JobFilter) ([]JobView, int, error) {
	conditions := make([]string, 0, 2)
	args := make([]any, 0, 4)
	if filter.UserID != "" {
		conditions = append(conditions, "j.user_id = ?")
		args = append(args, filter.UserID)
	}
	if filter.AgentRowID != "" {
		conditions = append(conditions, "j.agent_row_id = ?")
		args = append(args, filter.AgentRowID)
	}
	where := ""
	if len(conditions) > 0 {
		where = " WHERE " + strings.Join(conditions, " AND ")
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM jobs j`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if filter.Limit <= 0 {
		filter.Limit = 100
	}
	if filter.Limit > 500 {
		filter.Limit = 500
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	query := `
SELECT j.id, j.user_id, u.name, j.agent_row_id, a.agent_key, a.display_name, a.region,
       j.mode, j.concurrency, j.total, j.completed, j.status, j.created_at, j.updated_at, j.last_synced_at
FROM jobs j
JOIN users u ON u.id = j.user_id
JOIN agents a ON a.id = j.agent_row_id` + where + ` ORDER BY j.created_at DESC LIMIT ? OFFSET ?`
	args = append(args, filter.Limit, filter.Offset)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]JobView, 0)
	for rows.Next() {
		var (
			view                 JobView
			createdAt, updatedAt string
			lastSyncedAt         sql.NullString
		)
		if err = rows.Scan(&view.ID, &view.UserID, &view.UserName, &view.AgentRowID, &view.AgentID, &view.AgentName, &view.Region,
			&view.Mode, &view.Concurrency, &view.Total, &view.Completed, &view.Status, &createdAt, &updatedAt, &lastSyncedAt); err != nil {
			return nil, 0, err
		}
		view.CreatedAt = parseStoreTime(createdAt)
		view.UpdatedAt = parseStoreTime(updatedAt)
		view.LastSyncedAt = nullTime(lastSyncedAt)
		items = append(items, view)
	}
	return items, total, rows.Err()
}

func (s *Store) JobView(id string) (*JobView, error) {
	row := s.db.QueryRow(`
SELECT j.id, j.user_id, u.name, j.agent_row_id, a.agent_key, a.display_name, a.region,
       j.mode, j.concurrency, j.total, j.completed, j.status, j.created_at, j.updated_at, j.last_synced_at
FROM jobs j
JOIN users u ON u.id = j.user_id
JOIN agents a ON a.id = j.agent_row_id
WHERE j.id = ?`, id)
	var (
		view                 JobView
		createdAt, updatedAt string
		lastSyncedAt         sql.NullString
	)
	if err := row.Scan(&view.ID, &view.UserID, &view.UserName, &view.AgentRowID, &view.AgentID, &view.AgentName, &view.Region,
		&view.Mode, &view.Concurrency, &view.Total, &view.Completed, &view.Status, &createdAt, &updatedAt, &lastSyncedAt); err != nil {
		return nil, err
	}
	view.CreatedAt = parseStoreTime(createdAt)
	view.UpdatedAt = parseStoreTime(updatedAt)
	view.LastSyncedAt = nullTime(lastSyncedAt)
	return &view, nil
}

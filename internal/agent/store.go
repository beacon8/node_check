package agent

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
				return nil, fmt.Errorf("创建数据目录失败: %w", err)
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
		return nil, fmt.Errorf("打开 sqlite 失败: %w", err)
	}
	// 单连接即可满足 Agent 的写入串行化，避免 SQLITE_BUSY。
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
CREATE TABLE IF NOT EXISTS jobs (
	id TEXT PRIMARY KEY,
	agent_id TEXT NOT NULL,
	mode TEXT NOT NULL,
	concurrency INTEGER NOT NULL,
	total INTEGER NOT NULL,
	status TEXT NOT NULL,
	created_at TEXT NOT NULL,
	started_at TEXT,
	finished_at TEXT
);
CREATE TABLE IF NOT EXISTS results (
	job_id TEXT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
	idx INTEGER NOT NULL,
	seq INTEGER NOT NULL,
	payload TEXT NOT NULL,
	finished_at TEXT NOT NULL,
	PRIMARY KEY (job_id, idx)
);
CREATE INDEX IF NOT EXISTS idx_results_job_seq ON results(job_id, seq);
CREATE INDEX IF NOT EXISTS idx_jobs_status ON jobs(status);
CREATE TABLE IF NOT EXISTS idempotency_keys (
	key TEXT PRIMARY KEY,
	job_id TEXT NOT NULL,
	request_hash TEXT NOT NULL,
	created_at TEXT NOT NULL
);
`
	_, err := s.db.Exec(schema)
	if err != nil {
		return fmt.Errorf("初始化 sqlite 表失败: %w", err)
	}
	return nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func timeText(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTimeText(text string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, text)
}

func (s *Store) CreateJob(job *Job) error {
	_, err := s.db.Exec(
		`INSERT INTO jobs (id, agent_id, mode, concurrency, total, status, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		job.ID, job.AgentID, string(job.Mode), job.Concurrency, job.Total, job.Status, timeText(job.CreatedAt),
	)
	if err != nil {
		return fmt.Errorf("保存任务失败: %w", err)
	}
	return nil
}

// CreateJobIdempotent 在同一个事务里创建任务并记录幂等键。
// 同一个 key + 相同请求哈希返回已有 job；不同请求哈希返回 conflict。
func (s *Store) CreateJobIdempotent(job *Job, key, requestHash string) (existingJobID string, conflict bool, err error) {
	if key == "" {
		if err = s.CreateJob(job); err != nil {
			return "", false, err
		}
		return "", false, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", false, err
	}
	defer func() { _ = tx.Rollback() }()

	var storedJobID, storedHash string
	err = tx.QueryRow(`SELECT job_id, request_hash FROM idempotency_keys WHERE key = ?`, key).Scan(&storedJobID, &storedHash)
	if err == nil {
		if storedHash != requestHash {
			return "", true, nil
		}
		return storedJobID, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	if _, err = tx.Exec(
		`INSERT INTO jobs (id, agent_id, mode, concurrency, total, status, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		job.ID, job.AgentID, string(job.Mode), job.Concurrency, job.Total, job.Status, timeText(job.CreatedAt),
	); err != nil {
		return "", false, fmt.Errorf("保存任务失败: %w", err)
	}
	if _, err = tx.Exec(
		`INSERT INTO idempotency_keys (key, job_id, request_hash, created_at) VALUES (?, ?, ?, ?)`,
		key, job.ID, requestHash, timeText(job.CreatedAt),
	); err != nil {
		return "", false, fmt.Errorf("保存幂等键失败: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return "", false, err
	}
	return "", false, nil
}

func (s *Store) MarkRunning(jobID string, startedAt time.Time) error {
	_, err := s.db.Exec(`UPDATE jobs SET status = ?, started_at = ? WHERE id = ?`, StatusRunning, timeText(startedAt), jobID)
	return err
}

func (s *Store) AppendResult(jobID string, seq int, result Result) error {
	payload, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("序列化结果失败: %w", err)
	}
	_, err = s.db.Exec(
		`INSERT INTO results (job_id, idx, seq, payload, finished_at) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(job_id, idx) DO NOTHING`,
		jobID, result.Index, seq, string(payload), timeText(result.FinishedAt),
	)
	if err != nil {
		return fmt.Errorf("保存结果失败: %w", err)
	}
	return nil
}

func (s *Store) FinishJob(jobID string, status string, finishedAt time.Time) error {
	_, err := s.db.Exec(`UPDATE jobs SET status = ?, finished_at = ? WHERE id = ?`, status, timeText(finishedAt), jobID)
	return err
}

func (s *Store) GetJob(jobID string) (*Job, error) {
	row := s.db.QueryRow(
		`SELECT id, agent_id, mode, concurrency, total, status, created_at, started_at, finished_at FROM jobs WHERE id = ?`,
		jobID,
	)
	var (
		job                   Job
		mode                  string
		createdAt             string
		startedAt, finishedAt sql.NullString
	)
	if err := row.Scan(&job.ID, &job.AgentID, &mode, &job.Concurrency, &job.Total, &job.Status, &createdAt, &startedAt, &finishedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, fmt.Errorf("读取任务失败: %w", err)
	}
	job.Mode = Mode(mode)
	job.CreatedAt, _ = parseTimeText(createdAt)
	if startedAt.Valid {
		if parsed, err := parseTimeText(startedAt.String); err == nil {
			job.StartedAt = &parsed
		}
	}
	if finishedAt.Valid {
		if parsed, err := parseTimeText(finishedAt.String); err == nil {
			job.FinishedAt = &parsed
		}
	}

	rows, err := s.db.Query(`SELECT payload FROM results WHERE job_id = ? ORDER BY seq ASC`, jobID)
	if err != nil {
		return nil, fmt.Errorf("读取结果失败: %w", err)
	}
	defer rows.Close()
	job.Results = make([]Result, 0, job.Total)
	for rows.Next() {
		var payload string
		if err = rows.Scan(&payload); err != nil {
			return nil, fmt.Errorf("读取结果失败: %w", err)
		}
		var result Result
		if err = json.Unmarshal([]byte(payload), &result); err != nil {
			return nil, fmt.Errorf("解析结果失败: %w", err)
		}
		job.Results = append(job.Results, result)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("读取结果失败: %w", err)
	}
	job.Completed = len(job.Results)
	return &job, nil
}

func (s *Store) CountByStatus() (running int, queued int, err error) {
	rows, err := s.db.Query(`SELECT status, COUNT(*) FROM jobs WHERE status IN (?, ?) GROUP BY status`, StatusRunning, StatusQueued)
	if err != nil {
		return 0, 0, fmt.Errorf("统计任务失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var count int
		if err = rows.Scan(&status, &count); err != nil {
			return 0, 0, err
		}
		switch status {
		case StatusRunning:
			running = count
		case StatusQueued:
			queued = count
		}
	}
	return running, queued, rows.Err()
}

// MarkInterrupted 把未完成任务标记为中断，并为缺失的输入序号补一条可解释的结果。
// 保证 completed 最终等于 total，同时 status=interrupted 明确告知调用方。
func (s *Store) MarkInterrupted(jobID string, total int, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var maxSeq sql.NullInt64
	if err = tx.QueryRow(`SELECT MAX(seq) FROM results WHERE job_id = ?`, jobID).Scan(&maxSeq); err != nil {
		return err
	}
	seq := int(maxSeq.Int64)

	existingRows, err := tx.Query(`SELECT idx FROM results WHERE job_id = ?`, jobID)
	if err != nil {
		return err
	}
	existing := make(map[int]bool)
	for existingRows.Next() {
		var idx int
		if err = existingRows.Scan(&idx); err != nil {
			existingRows.Close()
			return err
		}
		existing[idx] = true
	}
	if err = existingRows.Err(); err != nil {
		existingRows.Close()
		return err
	}
	existingRows.Close()

	for idx := 1; idx <= total; idx++ {
		if existing[idx] {
			continue
		}
		seq++
		result := Result{
			Index:      idx,
			OK:         false,
			ErrorCode:  CodeInterrupted,
			Error:      "Agent 重启或停止，该节点未完成检测",
			FinishedAt: now,
		}
		payload, marshalErr := json.Marshal(result)
		if marshalErr != nil {
			return marshalErr
		}
		if _, err = tx.Exec(
			`INSERT INTO results (job_id, idx, seq, payload, finished_at) VALUES (?, ?, ?, ?, ?)
			 ON CONFLICT(job_id, idx) DO NOTHING`,
			jobID, idx, seq, string(payload), timeText(now),
		); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`UPDATE jobs SET status = ?, finished_at = ? WHERE id = ?`, StatusInterrupted, timeText(now), jobID); err != nil {
		return err
	}
	return tx.Commit()
}

// ReconcileInterrupted 在进程启动时调用：处理上次崩溃/停止遗留的 queued/running 任务。
func (s *Store) ReconcileInterrupted(now time.Time) (int, error) {
	rows, err := s.db.Query(`SELECT id, total FROM jobs WHERE status IN (?, ?)`, StatusQueued, StatusRunning)
	if err != nil {
		return 0, err
	}
	type pendingJob struct {
		id    string
		total int
	}
	var pending []pendingJob
	for rows.Next() {
		var job pendingJob
		if err = rows.Scan(&job.id, &job.total); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, job)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return 0, err
	}
	for _, job := range pending {
		var completedCount int
		if err = s.db.QueryRow(`SELECT COUNT(*) FROM results WHERE job_id = ?`, job.id).Scan(&completedCount); err != nil {
			return 0, err
		}
		if completedCount >= job.total {
			if err = s.FinishJob(job.id, StatusCompleted, now); err != nil {
				return 0, err
			}
			continue
		}
		if err = s.MarkInterrupted(job.id, job.total, now); err != nil {
			return 0, err
		}
	}
	return len(pending), nil
}

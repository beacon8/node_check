package bizdemo

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// PartnerItemSeed 是创建父任务时写入的单条输入状态。
// 解析失败/无可用 Agent 的条目直接带 completed 结果；其余为 pending。
type PartnerItemSeed struct {
	Index  int
	Status string
	Result *PartnerResult
}

type PartnerAgentSnapshot struct {
	Agent          Agent
	Capabilities   string
	MaxConcurrency int
	MaxNodesPerJob int
}

func (s *Store) CreatePartnerApp(app *PartnerApp) error {
	enabled := 0
	if app.Enabled {
		enabled = 1
	}
	_, err := s.db.Exec(`
INSERT INTO partner_apps (id, name, description, enabled, rate_limit_per_minute, max_in_flight, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		app.ID, app.Name, app.Description, enabled, app.RateLimitPerMinute, app.MaxInFlight,
		storeTime(app.CreatedAt), storeTime(app.UpdatedAt))
	if err != nil {
		return fmt.Errorf("保存第三方应用失败: %w", err)
	}
	return nil
}

func (s *Store) UpdatePartnerApp(app *PartnerApp) error {
	enabled := 0
	if app.Enabled {
		enabled = 1
	}
	_, err := s.db.Exec(`
UPDATE partner_apps SET name = ?, description = ?, enabled = ?, rate_limit_per_minute = ?, max_in_flight = ?, updated_at = ?
WHERE id = ?`,
		app.Name, app.Description, enabled, app.RateLimitPerMinute, app.MaxInFlight, storeTime(app.UpdatedAt), app.ID)
	return err
}

func (s *Store) SetPartnerAppEnabled(id string, enabled bool) error {
	flag := 0
	if enabled {
		flag = 1
	}
	_, err := s.db.Exec(`UPDATE partner_apps SET enabled = ?, updated_at = ? WHERE id = ?`, flag, storeTime(time.Now().UTC()), id)
	return err
}

func scanPartnerApp(scanner interface {
	Scan(dest ...any) error
}) (*PartnerApp, error) {
	var (
		app                PartnerApp
		enabled            int
		createdAt, updated string
	)
	if err := scanner.Scan(&app.ID, &app.Name, &app.Description, &enabled, &app.RateLimitPerMinute, &app.MaxInFlight, &createdAt, &updated); err != nil {
		return nil, err
	}
	app.Enabled = enabled == 1
	app.CreatedAt = parseStoreTime(createdAt)
	app.UpdatedAt = parseStoreTime(updated)
	return &app, nil
}

func (s *Store) PartnerApp(id string) (*PartnerApp, error) {
	row := s.db.QueryRow(`
SELECT id, name, description, enabled, rate_limit_per_minute, max_in_flight, created_at, updated_at
FROM partner_apps WHERE id = ?`, id)
	return scanPartnerApp(row)
}

func (s *Store) ListPartnerApps() ([]PartnerApp, error) {
	rows, err := s.db.Query(`
SELECT id, name, description, enabled, rate_limit_per_minute, max_in_flight, created_at, updated_at
FROM partner_apps ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	apps := make([]PartnerApp, 0)
	for rows.Next() {
		app, scanErr := scanPartnerApp(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		apps = append(apps, *app)
	}
	return apps, rows.Err()
}

func (s *Store) CreatePartnerKey(key *PartnerKey) error {
	_, err := s.db.Exec(`
INSERT INTO partner_keys (id, app_id, key_hash, prefix, created_at) VALUES (?, ?, ?, ?, ?)`,
		key.ID, key.AppID, key.Hash, key.Prefix, storeTime(key.CreatedAt))
	if err != nil {
		return fmt.Errorf("保存第三方 Key 失败: %w", err)
	}
	return nil
}

func scanPartnerKey(scanner interface {
	Scan(dest ...any) error
}) (*PartnerKey, error) {
	var (
		key                   PartnerKey
		createdAt             string
		revokedAt, lastUsedAt sql.NullString
	)
	if err := scanner.Scan(&key.ID, &key.AppID, &key.Hash, &key.Prefix, &createdAt, &revokedAt, &lastUsedAt); err != nil {
		return nil, err
	}
	key.CreatedAt = parseStoreTime(createdAt)
	key.RevokedAt = nullTime(revokedAt)
	key.LastUsedAt = nullTime(lastUsedAt)
	return &key, nil
}

func (s *Store) PartnerKeyByID(id string) (*PartnerKey, error) {
	row := s.db.QueryRow(`SELECT id, app_id, key_hash, prefix, created_at, revoked_at, last_used_at FROM partner_keys WHERE id = ?`, id)
	return scanPartnerKey(row)
}

func (s *Store) ListPartnerKeys(appID string) ([]PartnerKey, error) {
	rows, err := s.db.Query(`SELECT id, app_id, key_hash, prefix, created_at, revoked_at, last_used_at FROM partner_keys WHERE app_id = ? ORDER BY created_at DESC`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := make([]PartnerKey, 0)
	for rows.Next() {
		key, scanErr := scanPartnerKey(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		keys = append(keys, *key)
	}
	return keys, rows.Err()
}

func (s *Store) RevokePartnerKey(id string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE partner_keys SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, storeTime(now), id)
	return err
}

func (s *Store) RevokeAllPartnerKeys(appID string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE partner_keys SET revoked_at = ? WHERE app_id = ? AND revoked_at IS NULL`, storeTime(now), appID)
	return err
}

func (s *Store) MarkPartnerKeyUsed(id string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE partner_keys SET last_used_at = ? WHERE id = ?`, storeTime(now), id)
	return err
}

func optionalText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// CreatePartnerCheck 在事务里写父任务和全部输入序号。已决条目直接写结果。
func (s *Store) CreatePartnerCheck(check *PartnerCheck, items []PartnerItemSeed) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.Exec(`
INSERT INTO partner_checks (id, app_id, idempotency_key, request_hash, mode, concurrency, total, completed, ok_items, failed_items, status, error, created_at, started_at, finished_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		check.ID, check.AppID, optionalText(check.IdempotencyKey), check.RequestHash, check.Mode, check.Concurrency,
		check.Total, check.Completed, check.OKItems, check.FailedItems, check.Status, check.Error, storeTime(check.CreatedAt),
		optionalTime(check.StartedAt), optionalTime(check.FinishedAt))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return errPartnerIdempotencyConflict
		}
		return fmt.Errorf("保存第三方检查失败: %w", err)
	}
	for _, item := range items {
		payload := ""
		if item.Result != nil {
			encoded, marshalErr := json.Marshal(item.Result)
			if marshalErr != nil {
				return marshalErr
			}
			payload = string(encoded)
		}
		_, err = tx.Exec(`
INSERT INTO partner_items (check_id, idx, status, result, updated_at) VALUES (?, ?, ?, ?, ?)`,
			check.ID, item.Index, item.Status, optionalText(payload), storeTime(check.CreatedAt))
		if err != nil {
			return fmt.Errorf("保存第三方检查条目失败: %w", err)
		}
	}
	return tx.Commit()
}

var errPartnerIdempotencyConflict = errors.New("idempotency conflict")

func (s *Store) CountActivePartnerChecks(appID string) (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM partner_checks WHERE app_id = ? AND status IN (?, ?)`,
		appID, PartnerCheckQueued, PartnerCheckRunning).Scan(&count)
	return count, err
}

func scanPartnerCheck(scanner interface {
	Scan(dest ...any) error
}) (*PartnerCheck, error) {
	var (
		check                 PartnerCheck
		createdAt             string
		startedAt, finishedAt sql.NullString
	)
	if err := scanner.Scan(&check.ID, &check.AppID, &check.IdempotencyKey, &check.RequestHash, &check.Mode,
		&check.Concurrency, &check.Total, &check.Completed, &check.OKItems, &check.FailedItems, &check.Status,
		&check.Error, &createdAt, &startedAt, &finishedAt); err != nil {
		return nil, err
	}
	check.CreatedAt = parseStoreTime(createdAt)
	check.StartedAt = nullTime(startedAt)
	check.FinishedAt = nullTime(finishedAt)
	return &check, nil
}

func (s *Store) PartnerCheckByID(id string) (*PartnerCheck, error) {
	row := s.db.QueryRow(`
SELECT id, app_id, COALESCE(idempotency_key, ''), request_hash, mode, concurrency, total, completed, ok_items, failed_items,
       status, error, created_at, started_at, finished_at
FROM partner_checks WHERE id = ?`, id)
	return scanPartnerCheck(row)
}

func (s *Store) PartnerCheckByIdempotency(appID, key string) (*PartnerCheck, error) {
	row := s.db.QueryRow(`
SELECT id, app_id, COALESCE(idempotency_key, ''), request_hash, mode, concurrency, total, completed, ok_items, failed_items,
       status, error, created_at, started_at, finished_at
FROM partner_checks WHERE app_id = ? AND idempotency_key = ?`, appID, key)
	return scanPartnerCheck(row)
}

func (s *Store) MarkPartnerCheckRunning(id string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE partner_checks SET status = ?, started_at = COALESCE(started_at, ?) WHERE id = ?`,
		PartnerCheckRunning, storeTime(now), id)
	return err
}

func (s *Store) FinishPartnerCheck(id, status, message string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE partner_checks SET status = ?, error = ?, finished_at = ? WHERE id = ?`,
		status, message, storeTime(now), id)
	return err
}

func (s *Store) UpdatePartnerCheckProgress(id string) error {
	_, err := s.db.Exec(`
UPDATE partner_checks SET
  completed = (SELECT COUNT(*) FROM partner_items WHERE check_id = ? AND status = 'completed'),
  ok_items = (SELECT COUNT(*) FROM partner_items WHERE check_id = ? AND result IS NOT NULL AND json_extract(result, '$.ok') = 1),
  failed_items = (SELECT COUNT(*) FROM partner_items WHERE check_id = ? AND status = 'completed' AND (result IS NULL OR json_extract(result, '$.ok') = 0))
WHERE id = ?`, id, id, id, id)
	return err
}

func (s *Store) CreatePartnerChild(child *PartnerChild) error {
	_, err := s.db.Exec(`
INSERT INTO partner_children (id, check_id, agent_row_id, agent_key, region, agent_name, agent_job_id, dispatch_key, batch_size, status, error, created_at, updated_at, finished_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		child.ID, child.CheckID, child.AgentRowID, child.AgentKey, child.Region, child.AgentName, child.AgentJobID,
		child.DispatchKey, child.BatchSize, child.Status, child.Error, storeTime(child.CreatedAt), storeTime(child.UpdatedAt), optionalTime(child.FinishedAt))
	if err != nil {
		return fmt.Errorf("保存第三方子任务失败: %w", err)
	}
	return nil
}

func (s *Store) UpdatePartnerChild(id, status, agentJobID, message string, now time.Time) error {
	_, err := s.db.Exec(`
UPDATE partner_children SET status = ?, agent_job_id = COALESCE(NULLIF(?, ''), agent_job_id), error = ?, updated_at = ?,
       finished_at = CASE WHEN ? IN ('completed', 'failed', 'lost', 'interrupted') THEN ? ELSE finished_at END
WHERE id = ?`,
		status, agentJobID, message, storeTime(now), status, storeTime(now), id)
	return err
}

func (s *Store) PartnerChildByID(id string) (*PartnerChild, error) {
	row := s.db.QueryRow(`
SELECT id, check_id, agent_row_id, agent_key, region, agent_name, agent_job_id, dispatch_key, batch_size, status, error, created_at, updated_at, finished_at
FROM partner_children WHERE id = ?`, id)
	var (
		child                PartnerChild
		createdAt, updatedAt string
		finishedAt           sql.NullString
	)
	if err := row.Scan(&child.ID, &child.CheckID, &child.AgentRowID, &child.AgentKey, &child.Region, &child.AgentName,
		&child.AgentJobID, &child.DispatchKey, &child.BatchSize, &child.Status, &child.Error, &createdAt, &updatedAt, &finishedAt); err != nil {
		return nil, err
	}
	child.CreatedAt = parseStoreTime(createdAt)
	child.UpdatedAt = parseStoreTime(updatedAt)
	child.FinishedAt = nullTime(finishedAt)
	return &child, nil
}

func (s *Store) ListPartnerChildren(checkID string) ([]PartnerChild, error) {
	rows, err := s.db.Query(`
SELECT id, check_id, agent_row_id, agent_key, region, agent_name, agent_job_id, dispatch_key, batch_size, status, error, created_at, updated_at, finished_at
FROM partner_children WHERE check_id = ? ORDER BY created_at ASC`, checkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	children := make([]PartnerChild, 0)
	for rows.Next() {
		var (
			child                PartnerChild
			createdAt, updatedAt string
			finishedAt           sql.NullString
		)
		if err = rows.Scan(&child.ID, &child.CheckID, &child.AgentRowID, &child.AgentKey, &child.Region, &child.AgentName,
			&child.AgentJobID, &child.DispatchKey, &child.BatchSize, &child.Status, &child.Error, &createdAt, &updatedAt, &finishedAt); err != nil {
			return nil, err
		}
		child.CreatedAt = parseStoreTime(createdAt)
		child.UpdatedAt = parseStoreTime(updatedAt)
		child.FinishedAt = nullTime(finishedAt)
		children = append(children, child)
	}
	return children, rows.Err()
}

func (s *Store) MarkPartnerItemRunning(checkID string, index int, childID string, childIndex int, now time.Time) error {
	_, err := s.db.Exec(`
UPDATE partner_items SET status = 'running', child_id = ?, child_index = ?, updated_at = ?
WHERE check_id = ? AND idx = ? AND status = 'pending'`, childID, childIndex, storeTime(now), checkID, index)
	return err
}

func (s *Store) SetPartnerItemResult(checkID string, index int, result PartnerResult) error {
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
UPDATE partner_items SET status = 'completed', result = ?, updated_at = ? WHERE check_id = ? AND idx = ?`,
		string(encoded), storeTime(time.Now().UTC()), checkID, index)
	if err != nil {
		return err
	}
	return s.UpdatePartnerCheckProgress(checkID)
}

type PartnerItem struct {
	Index      int
	Status     string
	ChildID    string
	ChildIndex int
	Result     *PartnerResult
}

func (s *Store) PartnerItems(checkID string) ([]PartnerItem, error) {
	rows, err := s.db.Query(`SELECT idx, status, child_id, child_index, COALESCE(result, '') FROM partner_items WHERE check_id = ? ORDER BY idx ASC`, checkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]PartnerItem, 0)
	for rows.Next() {
		var (
			item    PartnerItem
			payload string
		)
		if err = rows.Scan(&item.Index, &item.Status, &item.ChildID, &item.ChildIndex, &payload); err != nil {
			return nil, err
		}
		if payload != "" {
			var result PartnerResult
			if err = json.Unmarshal([]byte(payload), &result); err != nil {
				return nil, err
			}
			item.Result = &result
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// PartnerCheckView 读取父任务、子任务和逐条结果。
func (s *Store) PartnerCheckView(id string) (*PartnerCheckView, error) {
	check, err := s.PartnerCheckByID(id)
	if err != nil {
		return nil, err
	}
	var appName string
	_ = s.db.QueryRow(`SELECT name FROM partner_apps WHERE id = ?`, check.AppID).Scan(&appName)
	view := &PartnerCheckView{
		CheckID: check.ID, AppID: check.AppID, AppName: appName, Status: check.Status, Mode: check.Mode,
		Concurrency: check.Concurrency, Total: check.Total, Completed: check.Completed,
		OKItems: check.OKItems, FailedItems: check.FailedItems, CreatedAt: check.CreatedAt,
		StartedAt: check.StartedAt, FinishedAt: check.FinishedAt, Error: check.Error,
		Agents: []PartnerAgentRef{}, Results: []PartnerResult{},
	}
	children, err := s.ListPartnerChildren(id)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	for _, child := range children {
		if seen[child.AgentRowID] {
			continue
		}
		seen[child.AgentRowID] = true
		view.Agents = append(view.Agents, PartnerAgentRef{
			AgentID: child.AgentKey, AgentName: child.AgentName, Region: child.Region, JobID: child.AgentJobID,
		})
	}
	items, err := s.PartnerItems(id)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.Result != nil {
			view.Results = append(view.Results, *item.Result)
			continue
		}
		view.Results = append(view.Results, PartnerResult{Index: item.Index, Status: item.Status})
	}
	return view, nil
}

type PartnerCheckFilter struct {
	AppID  string
	Status string
	Limit  int
	Offset int
}

func (s *Store) ListPartnerChecks(filter PartnerCheckFilter) ([]PartnerCheckView, int, error) {
	conditions := make([]string, 0, 2)
	args := make([]any, 0, 3)
	if filter.AppID != "" {
		conditions = append(conditions, "c.app_id = ?")
		args = append(args, filter.AppID)
	}
	if filter.Status != "" {
		conditions = append(conditions, "c.status = ?")
		args = append(args, filter.Status)
	}
	where := ""
	if len(conditions) > 0 {
		where = " WHERE " + strings.Join(conditions, " AND ")
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM partner_checks c`+where, args...).Scan(&total); err != nil {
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
SELECT c.id, c.app_id, a.name, c.mode, c.concurrency, c.total, c.completed, c.ok_items, c.failed_items,
       c.status, c.error, c.created_at, c.started_at, c.finished_at
FROM partner_checks c JOIN partner_apps a ON a.id = c.app_id` + where + ` ORDER BY c.created_at DESC LIMIT ? OFFSET ?`
	args = append(args, filter.Limit, filter.Offset)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]PartnerCheckView, 0)
	for rows.Next() {
		var (
			view                  PartnerCheckView
			createdAt             string
			startedAt, finishedAt sql.NullString
		)
		if err = rows.Scan(&view.CheckID, &view.AppID, &view.AppName, &view.Mode, &view.Concurrency,
			&view.Total, &view.Completed, &view.OKItems, &view.FailedItems, &view.Status, &view.Error,
			&createdAt, &startedAt, &finishedAt); err != nil {
			return nil, 0, err
		}
		view.CreatedAt = parseStoreTime(createdAt)
		view.StartedAt = nullTime(startedAt)
		view.FinishedAt = nullTime(finishedAt)
		view.Agents = []PartnerAgentRef{}
		view.Results = []PartnerResult{}
		items = append(items, view)
	}
	return items, total, rows.Err()
}

// ReconcilePartnerChecks 在进程启动时对有界收尾：所有未完成父任务标记 interrupted，
// 未完成条目补 partner_interrupted；子任务标记 lost。不会重新派发未知任务，避免重复检测。
func (s *Store) ReconcilePartnerChecks(now time.Time) (int, error) {
	rows, err := s.db.Query(`SELECT id FROM partner_checks WHERE status IN (?, ?)`, PartnerCheckQueued, PartnerCheckRunning)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		items, itemErr := s.PartnerItems(id)
		if itemErr != nil {
			return 0, itemErr
		}
		for _, item := range items {
			if item.Status == "completed" {
				continue
			}
			result := PartnerResult{
				Index:      item.Index,
				Status:     "completed",
				OK:         false,
				ErrorCode:  PartnerCodePartnerInterrupted,
				Error:      "网关重启或停止，未完成的节点检测已中断",
				FinishedAt: now,
			}
			if setErr := s.SetPartnerItemResult(id, item.Index, result); setErr != nil {
				return 0, setErr
			}
		}
		if _, err = s.db.Exec(`UPDATE partner_children SET status = 'lost', error = ?, updated_at = ?, finished_at = ? WHERE check_id = ? AND status IN ('dispatching', 'running')`,
			"网关重启，子任务状态未知，未重新派发", storeTime(now), storeTime(now), id); err != nil {
			return 0, err
		}
		if err = s.FinishPartnerCheck(id, PartnerCheckInterrupted, "网关重启或停止，任务已中断；未完成的节点不会重复派发", now); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

func (s *Store) SetAgentCapabilities(agentID, payload string, now time.Time) error {
	_, err := s.db.Exec(`
INSERT INTO agent_capabilities (agent_id, payload, updated_at) VALUES (?, ?, ?)
ON CONFLICT(agent_id) DO UPDATE SET payload = excluded.payload, updated_at = excluded.updated_at`,
		agentID, payload, storeTime(now))
	return err
}

func (s *Store) AgentCapabilities(agentID string) (string, error) {
	var payload string
	err := s.db.QueryRow(`SELECT payload FROM agent_capabilities WHERE agent_id = ?`, agentID).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return payload, err
}

// ListHealthyPartnerAgents 只返回手动启用且最近一次 /info 校验成功的 Agent。
// 手动停用优先；健康失败由 MarkAgentContact(false) 摘除，巡检恢复后自动回池。
func (s *Store) ListHealthyPartnerAgents() ([]PartnerAgentSnapshot, error) {
	rows, err := s.db.Query(`
SELECT a.id, a.agent_key, a.display_name, a.region, a.api_url, a.token, a.enabled,
       a.created_at, a.updated_at, a.last_check_at, a.last_check_ok, a.last_ok_at, a.last_error, a.last_error_at,
       COALESCE(c.payload, '')
FROM agents a LEFT JOIN agent_capabilities c ON c.agent_id = a.id
WHERE a.enabled = 1 AND a.last_check_ok = 1
ORDER BY a.region, a.display_name, a.agent_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	agents := make([]PartnerAgentSnapshot, 0)
	for rows.Next() {
		var (
			agent                 Agent
			enabled               int
			createdAt, updatedAt  string
			lastCheckAt, lastOKAt sql.NullString
			lastCheckOK           sql.NullBool
			lastError             string
			lastErrorAt           sql.NullString
			capabilities          string
		)
		if err = rows.Scan(&agent.ID, &agent.AgentKey, &agent.DisplayName, &agent.Region, &agent.APIURL, &agent.Token,
			&enabled, &createdAt, &updatedAt, &lastCheckAt, &lastCheckOK, &lastOKAt, &lastError, &lastErrorAt,
			&capabilities); err != nil {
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
		agents = append(agents, PartnerAgentSnapshot{Agent: agent, Capabilities: capabilities})
	}
	return agents, rows.Err()
}

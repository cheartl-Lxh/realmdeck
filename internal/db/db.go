package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/cheartl-Lxh/realmdeck/internal/config"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS instance (
	id TEXT PRIMARY KEY,
	display_name TEXT NOT NULL DEFAULT '',
	game TEXT NOT NULL,
	version TEXT NOT NULL DEFAULT '',
	server_dir TEXT NOT NULL DEFAULT '',
	save_dir TEXT NOT NULL DEFAULT '',
	game_world TEXT NOT NULL DEFAULT '',
	game_name TEXT NOT NULL DEFAULT '',
	ports_json TEXT NOT NULL DEFAULT '{}',
	status TEXT NOT NULL DEFAULT 'stopped',
	pid INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS snapshot (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	instance_id TEXT NOT NULL,
	created_at TEXT NOT NULL,
	path TEXT NOT NULL,
	size_bytes INTEGER NOT NULL,
	trigger_reason TEXT NOT NULL,
	mod_manifest_hash TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS mod (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	instance_id TEXT NOT NULL,
	name TEXT NOT NULL,
	version TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1,
	source_file TEXT NOT NULL DEFAULT '',
	sha256 TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS job (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	instance_id TEXT NOT NULL DEFAULT '',
	job_type TEXT NOT NULL,
	status TEXT NOT NULL,
	progress INTEGER NOT NULL DEFAULT 0,
	error_msg TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS event (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	instance_id TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	event_type TEXT NOT NULL,
	message TEXT NOT NULL,
	actor TEXT NOT NULL DEFAULT 'system',
	role TEXT NOT NULL DEFAULT 'system',
	result TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS audit_log (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	created_at TEXT NOT NULL,
	actor TEXT NOT NULL,
	role TEXT NOT NULL,
	action TEXT NOT NULL,
	target TEXT NOT NULL,
	params_summary TEXT NOT NULL DEFAULT '',
	result TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS user (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	role TEXT NOT NULL DEFAULT 'admin',
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS item_catalog (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	instance_id TEXT NOT NULL,
	item_id TEXT NOT NULL,
	display_name TEXT NOT NULL DEFAULT '',
	icon_path TEXT NOT NULL DEFAULT '',
	mod_source TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);
`

type Store struct {
	sql *sql.DB
}

type AuditEntry struct {
	ID            int64
	CreatedAt     string
	Actor         string
	Role          string
	Action        string
	Target        string
	ParamsSummary string
	Result        string
}

type EventEntry struct {
	ID         int64  `json:"id"`
	InstanceID string `json:"instance_id"`
	CreatedAt  string `json:"created_at"`
	EventType  string `json:"event_type"`
	Message    string `json:"message"`
	Actor      string `json:"actor"`
	Role       string `json:"role"`
	Result     string `json:"result"`
}

type ItemCatalogEntry struct {
	ItemID      string `json:"item_id"`
	DisplayName string `json:"display_name"`
	IconPath    string `json:"icon_path"`
	ModSource   string `json:"mod_source"`
	UpdatedAt   string `json:"updated_at"`
}

type StatusSummary struct {
	InstanceCount   int
	UserCount       int
	InterruptedJobs int
	AuditCount      int
}

type JobEntry struct {
	ID         int64  `json:"id"`
	InstanceID string `json:"instance_id"`
	JobType    string `json:"job_type"`
	Status     string `json:"status"`
	Progress   int    `json:"progress"`
	ErrorMsg   string `json:"error_msg,omitempty"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at,omitempty"`
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("mkdir db dir: %w", err)
	}
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", path, err)
	}
	// Single writer avoids SQLITE_BUSY storms on embedded local state.db.
	conn.SetMaxOpenConns(1)

	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA busy_timeout=5000;",
	} {
		if _, err := conn.Exec(pragma); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("exec %s: %w", pragma, err)
		}
	}
	if _, err := conn.Exec(schemaSQL); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	return &Store{sql: conn}, nil
}

func (s *Store) Close() error {
	return s.sql.Close()
}

func (s *Store) JournalMode() (string, error) {
	var mode string
	err := s.sql.QueryRow("PRAGMA journal_mode;").Scan(&mode)
	return mode, err
}

// SyncInstanceIndex refreshes read-only config columns from instance.yaml without overwriting runtime status/pid.
func (s *Store) SyncInstanceIndex(inst *config.Instance) error {
	if err := inst.Validate(); err != nil {
		return err
	}
	portsJSON, err := json.Marshal(inst.Ports)
	if err != nil {
		return fmt.Errorf("marshal ports: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)

	tx, err := s.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`
		INSERT INTO instance (id, display_name, game, version, server_dir, save_dir, game_world, game_name, ports_json, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			display_name = excluded.display_name,
			game = excluded.game,
			version = excluded.version,
			server_dir = excluded.server_dir,
			save_dir = excluded.save_dir,
			game_world = excluded.game_world,
			game_name = excluded.game_name,
			ports_json = excluded.ports_json,
			updated_at = excluded.updated_at
	`, inst.ID, inst.DisplayName, inst.Game, inst.Version, inst.ServerDir, inst.SaveDir, inst.GameWorld, inst.GameName, string(portsJSON), now)
	if err != nil {
		return fmt.Errorf("upsert instance index %s: %w", inst.ID, err)
	}

	if _, err := tx.Exec("DELETE FROM mod WHERE instance_id = ?", inst.ID); err != nil {
		return fmt.Errorf("clear mod index %s: %w", inst.ID, err)
	}
	for _, m := range inst.Mods {
		enabled := 0
		if m.Enabled {
			enabled = 1
		}
		if _, err := tx.Exec(`
			INSERT INTO mod (instance_id, name, version, enabled, source_file, sha256)
			VALUES (?, ?, ?, ?, ?, ?)
		`, inst.ID, m.Name, m.Version, enabled, m.SourceFile, m.SHA256); err != nil {
			return fmt.Errorf("insert mod index %s: %w", m.Name, err)
		}
	}
	return tx.Commit()
}

func (s *Store) SetInstanceRuntime(id, status string, pid int) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.sql.Exec(`UPDATE instance SET status = ?, pid = ?, updated_at = ? WHERE id = ?`, status, pid, now, id)
	return err
}

func (s *Store) GetInstanceStatus(id string) (string, int, error) {
	var status string
	var pid int
	err := s.sql.QueryRow(`SELECT status, pid FROM instance WHERE id = ?`, id).Scan(&status, &pid)
	return status, pid, err
}

func (s *Store) StartJob(instanceID, jobType string) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.sql.Exec(`
		INSERT INTO job (instance_id, job_type, status, progress, started_at)
		VALUES (?, ?, 'running', 0, ?)
	`, instanceID, jobType, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateJobProgress(id int64, progress int) error {
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	_, err := s.sql.Exec(`UPDATE job SET progress = ? WHERE id = ?`, progress, id)
	return err
}

func (s *Store) FinishJob(id int64, status, errMsg string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	progress := 100
	if status != "succeeded" {
		// Preserve current progress on failed/interrupted jobs.
		_ = s.sql.QueryRow(`SELECT progress FROM job WHERE id = ?`, id).Scan(&progress)
	}
	_, err := s.sql.Exec(`
		UPDATE job SET status = ?, progress = ?, error_msg = ?, finished_at = ?
		WHERE id = ?
	`, status, progress, errMsg, now, id)
	return err
}

func (s *Store) GetLatestJob(instanceID, jobType string) (*JobEntry, error) {
	var j JobEntry
	err := s.sql.QueryRow(`
		SELECT id, instance_id, job_type, status, progress, error_msg, started_at, finished_at
		FROM job WHERE instance_id = ? AND job_type = ? ORDER BY id DESC LIMIT 1
	`, instanceID, jobType).Scan(&j.ID, &j.InstanceID, &j.JobType, &j.Status, &j.Progress, &j.ErrorMsg, &j.StartedAt, &j.FinishedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func (s *Store) RecoverInterruptedJobs() (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.sql.Exec(`
		UPDATE job SET status = 'interrupted', error_msg = 'process restarted while running', finished_at = ?
		WHERE status = 'running'
	`, now)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) AppendAudit(e AuditEntry) error {
	if e.CreatedAt == "" {
		e.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := s.sql.Exec(`
		INSERT INTO audit_log (created_at, actor, role, action, target, params_summary, result)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, e.CreatedAt, e.Actor, e.Role, e.Action, e.Target, e.ParamsSummary, e.Result)
	return err
}

func (s *Store) ListAudit(limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.sql.Query(`
		SELECT id, created_at, actor, role, action, target, params_summary, result
		FROM audit_log ORDER BY id DESC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.Actor, &e.Role, &e.Action, &e.Target, &e.ParamsSummary, &e.Result); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) AppendEvent(e EventEntry) error {
	if e.CreatedAt == "" {
		e.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if e.Actor == "" {
		e.Actor = "system"
	}
	if e.Role == "" {
		e.Role = "system"
	}
	_, err := s.sql.Exec(`
		INSERT INTO event (instance_id, created_at, event_type, message, actor, role, result)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, e.InstanceID, e.CreatedAt, e.EventType, e.Message, e.Actor, e.Role, e.Result)
	return err
}

func (s *Store) ListEvents(instanceID string, limit int) ([]EventEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	var rows *sql.Rows
	var err error
	if instanceID != "" {
		rows, err = s.sql.Query(`
			SELECT id, instance_id, created_at, event_type, message, actor, role, result
			FROM event WHERE instance_id = ? ORDER BY id DESC LIMIT ?
		`, instanceID, limit)
	} else {
		rows, err = s.sql.Query(`
			SELECT id, instance_id, created_at, event_type, message, actor, role, result
			FROM event ORDER BY id DESC LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []EventEntry{}
	for rows.Next() {
		var e EventEntry
		if err := rows.Scan(&e.ID, &e.InstanceID, &e.CreatedAt, &e.EventType, &e.Message, &e.Actor, &e.Role, &e.Result); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) RecordSnapshot(instanceID, createdAt, path string, sizeBytes int64, triggerReason, modHash string) error {
	if createdAt == "" {
		createdAt = time.Now().UTC().Format(config.TimestampLayoutUTC)
	}
	_, err := s.sql.Exec(`
		INSERT INTO snapshot (instance_id, created_at, path, size_bytes, trigger_reason, mod_manifest_hash)
		VALUES (?, ?, ?, ?, ?, ?)
	`, instanceID, createdAt, path, sizeBytes, triggerReason, modHash)
	return err
}

func (s *Store) ReplaceItemCatalog(instanceID string, items []ItemCatalogEntry) error {
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec("DELETE FROM item_catalog WHERE instance_id = ?", instanceID); err != nil {
		return fmt.Errorf("clear item catalog %s: %w", instanceID, err)
	}
	stmt, err := tx.Prepare(`
		INSERT INTO item_catalog (instance_id, item_id, display_name, icon_path, mod_source, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()

	for _, it := range items {
		ts := it.UpdatedAt
		if ts == "" {
			ts = now
		}
		if _, err := stmt.Exec(instanceID, it.ItemID, it.DisplayName, it.IconPath, it.ModSource, ts); err != nil {
			return fmt.Errorf("insert item %s: %w", it.ItemID, err)
		}
	}
	return tx.Commit()
}

func (s *Store) SearchItemCatalog(instanceID, query string, limit int) ([]ItemCatalogEntry, error) {
	items, _, _, err := s.SearchItemCatalogFiltered(instanceID, query, "", limit)
	return items, err
}

func (s *Store) SearchItemCatalogFiltered(instanceID, query, modSource string, limit int) ([]ItemCatalogEntry, int, []string, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	trimmedQ := strings.TrimSpace(query)
	trimmedSrc := strings.TrimSpace(modSource)

	where := []string{"instance_id = ?"}
	args := []any{instanceID}
	if trimmedQ != "" {
		like := "%" + trimmedQ + "%"
		where = append(where, "(item_id LIKE ? OR display_name LIKE ?)")
		args = append(args, like, like)
	}
	if trimmedSrc != "" {
		where = append(where, "mod_source = ?")
		args = append(args, trimmedSrc)
	}
	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := s.sql.QueryRow("SELECT COUNT(*) FROM item_catalog WHERE "+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, nil, err
	}

	srcRows, err := s.sql.Query(`
		SELECT DISTINCT mod_source FROM item_catalog WHERE instance_id = ? ORDER BY mod_source ASC
	`, instanceID)
	if err != nil {
		return nil, 0, nil, err
	}
	sources := []string{}
	for srcRows.Next() {
		var src string
		if err := srcRows.Scan(&src); err != nil {
			_ = srcRows.Close()
			return nil, 0, nil, err
		}
		if src != "" {
			sources = append(sources, src)
		}
	}
	_ = srcRows.Close()

	listArgs := append(append([]any{}, args...), limit)
	rows, err := s.sql.Query(
		"SELECT item_id, display_name, icon_path, mod_source, updated_at FROM item_catalog WHERE "+whereSQL+" ORDER BY item_id ASC LIMIT ?",
		listArgs...,
	)
	if err != nil {
		return nil, 0, nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []ItemCatalogEntry{}
	for rows.Next() {
		var it ItemCatalogEntry
		if err := rows.Scan(&it.ItemID, &it.DisplayName, &it.IconPath, &it.ModSource, &it.UpdatedAt); err != nil {
			return nil, 0, nil, err
		}
		out = append(out, it)
	}
	return out, total, sources, rows.Err()
}

type UserRecord struct {
	Username     string
	PasswordHash string
	Role         string
}

type InstanceSummary struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Game        string `json:"game"`
	Version     string `json:"version"`
	GameWorld   string `json:"game_world"`
	GameName    string `json:"game_name"`
	PortsJSON   string `json:"ports_json"`
	Status      string `json:"status"`
	PID         int    `json:"pid"`
	UpdatedAt   string `json:"updated_at"`
}

func (s *Store) GetUser(username string) (UserRecord, error) {
	var u UserRecord
	err := s.sql.QueryRow(`SELECT username, password_hash, role FROM user WHERE username = ?`, username).
		Scan(&u.Username, &u.PasswordHash, &u.Role)
	return u, err
}

func (s *Store) ListInstances() ([]InstanceSummary, error) {
	rows, err := s.sql.Query(`
		SELECT id, display_name, game, version, game_world, game_name, ports_json, status, pid, updated_at
		FROM instance ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []InstanceSummary{}
	for rows.Next() {
		var it InstanceSummary
		if err := rows.Scan(&it.ID, &it.DisplayName, &it.Game, &it.Version, &it.GameWorld, &it.GameName, &it.PortsJSON, &it.Status, &it.PID, &it.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// DeleteInstance removes an instance and its associated index rows in one transaction.
func (s *Store) DeleteInstance(id string) error {
	tx, err := s.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`DELETE FROM item_catalog WHERE instance_id = ?`,
		`DELETE FROM snapshot WHERE instance_id = ?`,
		`DELETE FROM mod WHERE instance_id = ?`,
		`DELETE FROM job WHERE instance_id = ?`,
		`DELETE FROM event WHERE instance_id = ?`,
		`DELETE FROM instance WHERE id = ?`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UpsertUser(username, passwordHash, role string) error {
	if username == "" || passwordHash == "" {
		return fmt.Errorf("username and password hash are required")
	}
	if role == "" {
		role = "admin"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.sql.Exec(`
		INSERT INTO user (username, password_hash, role, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(username) DO UPDATE SET
			password_hash = excluded.password_hash,
			role = excluded.role
	`, username, passwordHash, role, now)
	return err
}

func (s *Store) Summary() (StatusSummary, error) {
	var sum StatusSummary
	if err := s.sql.QueryRow("SELECT COUNT(*) FROM instance").Scan(&sum.InstanceCount); err != nil {
		return sum, err
	}
	if err := s.sql.QueryRow("SELECT COUNT(*) FROM user").Scan(&sum.UserCount); err != nil {
		return sum, err
	}
	if err := s.sql.QueryRow("SELECT COUNT(*) FROM job WHERE status = 'interrupted'").Scan(&sum.InterruptedJobs); err != nil {
		return sum, err
	}
	if err := s.sql.QueryRow("SELECT COUNT(*) FROM audit_log").Scan(&sum.AuditCount); err != nil {
		return sum, err
	}
	return sum, nil
}

package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type queryer interface {
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
	Exec(query string, args ...any) (sql.Result, error)
}

type rowScanner interface {
	Scan(dest ...any) error
}

type Store struct {
	db *sql.DB
	cfg *Config
}

const vehicleColumns = `id, raw_json, status, called_count, last_called_at, done_at, play_requested_at, played_at, play_target_device, play_request_id, play_result, play_error, evaluation_json, visible_after, created_at, updated_at, ord`

var ErrNotFound = errors.New("not found")

func OpenStore(cfg *Config) (*Store, error) {
	dir := filepath.Dir(cfg.DBFile)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", cfg.DBFile)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, err
		}
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS vehicles (
			id TEXT PRIMARY KEY,
			raw_json TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'pending',
			called_count INTEGER NOT NULL DEFAULT 0,
			last_called_at TEXT,
			done_at TEXT,
			play_requested_at TEXT,
			played_at TEXT,
			play_target_device TEXT,
			play_request_id TEXT,
			play_result TEXT,
			play_error TEXT,
			evaluation_json TEXT,
			visible_after TEXT,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			ord INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_vehicles_ord ON vehicles(ord)`,
		`CREATE TABLE IF NOT EXISTS commands (
			id TEXT PRIMARY KEY,
			type TEXT NOT NULL,
			plate TEXT NOT NULL DEFAULT '',
			gagal INTEGER NOT NULL DEFAULT 0,
			target_device TEXT,
			created_at TEXT NOT NULL,
			done_at TEXT,
			result TEXT,
			error TEXT,
			ord INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS devices (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			last_seen TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			return nil, err
		}
	}
	s := &Store{db: db, cfg: cfg}
	if err := s.importLegacyIfNeeded(cfg.DataFile); err != nil {
		log.Printf("[store] legacy import warning: %v", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func nullStrPtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}

func rawFromNull(ns sql.NullString) json.RawMessage {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" || strings.TrimSpace(ns.String) == "null" {
		return nil
	}
	return json.RawMessage(ns.String)
}

func argStrPtr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func argRaw(raw json.RawMessage) any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return string(raw)
}

func scanVehicle(r rowScanner) (*Vehicle, error) {
	var v Vehicle
	var raw string
	var last, done, preq, played, target, reqid, result, playErr, eval, visible sql.NullString
	err := r.Scan(
		&v.ID, &raw, &v.Status, &v.CalledCount,
		&last, &done, &preq, &played, &target, &reqid,
		&result, &playErr, &eval, &visible,
		&v.CreatedAt, &v.UpdatedAt, &v.Ord,
	)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		raw = "{}"
	}
	v.Raw = json.RawMessage(raw)
	v.LastCalledAt = nullStrPtr(last)
	v.DoneAt = nullStrPtr(done)
	v.PlayRequestedAt = nullStrPtr(preq)
	v.PlayedAt = nullStrPtr(played)
	v.PlayTargetDevice = nullStrPtr(target)
	v.PlayRequestID = nullStrPtr(reqid)
	v.PlayResult = nullStrPtr(result)
	v.PlayError = nullStrPtr(playErr)
	v.Evaluation = rawFromNull(eval)
	v.VisibleAfter = nullStrPtr(visible)
	return &v, nil
}

func getSetting(q queryer, key string) (string, bool, error) {
	var val string
	err := q.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func setSetting(q queryer, key, val string) error {
	_, err := q.Exec(`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, val)
	return err
}

func deleteSetting(q queryer, key string) error {
	_, err := q.Exec(`DELETE FROM settings WHERE key = ?`, key)
	return err
}

func (s *Store) Headers() ([]string, error) {
	val, ok, err := getSetting(s.db, "headers")
	if err != nil {
		return nil, err
	}
	if !ok || strings.TrimSpace(val) == "" {
		return []string{}, nil
	}
	var headers []string
	if err := json.Unmarshal([]byte(val), &headers); err != nil {
		return []string{}, nil
	}
	if headers == nil {
		headers = []string{}
	}
	return headers, nil
}

func setHeaders(q queryer, headers []string) error {
	if headers == nil {
		headers = []string{}
	}
	b, err := json.Marshal(headers)
	if err != nil {
		return err
	}
	return setSetting(q, "headers", string(b))
}

func (s *Store) LastSync() (*string, error) {
	val, ok, err := getSetting(s.db, "last_sync")
	if err != nil {
		return nil, err
	}
	if !ok || val == "" {
		return nil, nil
	}
	v := val
	return &v, nil
}

func (s *Store) SetLastSync(now string) error {
	return setSetting(s.db, "last_sync", now)
}

func (s *Store) GetPaused() (bool, error) {
	val, ok, err := getSetting(s.db, "paused")
	if err != nil || !ok {
		return false, err
	}
	return val == "true", nil
}

func (s *Store) SetPaused(paused bool) error {
	v := "false"
	if paused {
		v = "true"
	}
	return setSetting(s.db, "paused", v)
}

func (s *Store) GetSyncState() (attempt, success, lastErr *string, err error) {
	attempt, err = s.getOptSetting("sync_attempt")
	if err != nil {
		return
	}
	success, err = s.getOptSetting("sync_success")
	if err != nil {
		return
	}
	lastErr, err = s.getOptSetting("sync_error")
	return
}

func (s *Store) getOptSetting(key string) (*string, error) {
	val, ok, err := getSetting(s.db, key)
	if err != nil {
		return nil, err
	}
	if !ok || val == "" {
		return nil, nil
	}
	v := val
	return &v, nil
}

func (s *Store) MarkSyncAttempt(now string) error {
	return setSetting(s.db, "sync_attempt", now)
}

func (s *Store) MarkSyncSuccess(now string) error {
	if err := setSetting(s.db, "sync_attempt", now); err != nil {
		return err
	}
	if err := setSetting(s.db, "sync_success", now); err != nil {
		return err
	}
	return deleteSetting(s.db, "sync_error")
}

func (s *Store) MarkSyncError(now, msg string) error {
	if err := setSetting(s.db, "sync_attempt", now); err != nil {
		return err
	}
	return setSetting(s.db, "sync_error", msg)
}

func (s *Store) GetVehicle(id string) (*Vehicle, error) {
	v, err := scanVehicle(s.db.QueryRow(`SELECT `+vehicleColumns+` FROM vehicles WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

func (s *Store) ListVisibleVehicles(now string) ([]Vehicle, error) {
	rows, err := s.db.Query(`SELECT `+vehicleColumns+` FROM vehicles
		WHERE status != 'done' AND (visible_after IS NULL OR visible_after = '' OR visible_after <= ?)
		ORDER BY ord DESC`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Vehicle{}
	for rows.Next() {
		v, err := scanVehicle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

func updateVehicle(q queryer, v *Vehicle) error {
	_, err := q.Exec(`UPDATE vehicles SET
		raw_json = ?, status = ?, called_count = ?, last_called_at = ?, done_at = ?,
		play_requested_at = ?, played_at = ?, play_target_device = ?, play_request_id = ?,
		play_result = ?, play_error = ?, evaluation_json = ?, visible_after = ?,
		created_at = ?, updated_at = ? WHERE id = ?`,
		string(v.Raw), v.Status, v.CalledCount, argStrPtr(v.LastCalledAt), argStrPtr(v.DoneAt),
		argStrPtr(v.PlayRequestedAt), argStrPtr(v.PlayedAt), argStrPtr(v.PlayTargetDevice), argStrPtr(v.PlayRequestID),
		argStrPtr(v.PlayResult), argStrPtr(v.PlayError), argRaw(v.Evaluation), argStrPtr(v.VisibleAfter),
		v.CreatedAt, v.UpdatedAt, v.ID,
	)
	return err
}

func insertVehicle(q queryer, v *Vehicle) error {
	_, err := q.Exec(`INSERT INTO vehicles (`+vehicleColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		v.ID, string(v.Raw), v.Status, v.CalledCount, argStrPtr(v.LastCalledAt), argStrPtr(v.DoneAt),
		argStrPtr(v.PlayRequestedAt), argStrPtr(v.PlayedAt), argStrPtr(v.PlayTargetDevice), argStrPtr(v.PlayRequestID),
		argStrPtr(v.PlayResult), argStrPtr(v.PlayError), argRaw(v.Evaluation), argStrPtr(v.VisibleAfter),
		v.CreatedAt, v.UpdatedAt, v.Ord,
	)
	return err
}

func clearPlayRequest(v *Vehicle, updatedAt string) {
	v.PlayRequestedAt = nil
	v.PlayRequestID = nil
	v.PlayTargetDevice = nil
	v.UpdatedAt = updatedAt
}

func (s *Store) ExpireStalePlayRequests(now time.Time, ttl time.Duration) error {
	nowStr := formatISO(now)
	rows, err := s.db.Query(`SELECT id, play_requested_at, played_at FROM vehicles WHERE play_requested_at IS NOT NULL`)
	if err != nil {
		return err
	}
	type staleRow struct{ id string }
	var stale []staleRow
	for rows.Next() {
		var id string
		var preq, played sql.NullString
		if err := rows.Scan(&id, &preq, &played); err != nil {
			rows.Close()
			return err
		}
		shouldClear := false
		if played.Valid && played.String != "" {
			shouldClear = true
		} else if !preq.Valid {
			shouldClear = true
		} else if t, err := parseISOTime(preq.String); err != nil {
			shouldClear = true
		} else if now.Sub(t) > ttl {
			shouldClear = true
		}
		if shouldClear {
			stale = append(stale, staleRow{id: id})
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, st := range stale {
		if _, err := s.db.Exec(`UPDATE vehicles SET play_requested_at = NULL, play_request_id = NULL, play_target_device = NULL, updated_at = ? WHERE id = ?`, nowStr, st.id); err != nil {
			return err
		}
	}
	return nil
}

func resolveRowID(raw map[string]any, keyColumn string) string {
	id := ""
	if keyColumn != "" {
		id = mapField(raw, keyColumn)
	}
	if id == "" {
		for _, k := range []string{"NOMOR UJI", "ID", "id", "Id"} {
			if v := mapField(raw, k); v != "" {
				id = v
				break
			}
		}
	}
	if id == "" {
		for _, k := range []string{"NOMOR KENDARAAN", "plate", "Plate"} {
			if v := mapField(raw, k); v != "" {
				id = v
				break
			}
		}
	}
	if id == "" {
		id = "row-" + randomID(8)
	}
	if id == "|" {
		id = "row-" + randomID(8)
	}
	return id
}

func (s *Store) ApplyIngest(payload IngestPayload, source string, holdMs int) (IngestStats, error) {
	stats := IngestStats{Received: len(payload.Rows), Source: source}
	tx, err := s.db.Begin()
	if err != nil {
		return stats, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	existing := map[string]*Vehicle{}
	rows, err := tx.Query(`SELECT ` + vehicleColumns + ` FROM vehicles`)
	if err != nil {
		return stats, err
	}
	var maxOrd int64
	for rows.Next() {
		v, scanErr := scanVehicle(rows)
		if scanErr != nil {
			rows.Close()
			return stats, scanErr
		}
		existing[v.ID] = v
		if v.Ord > maxOrd {
			maxOrd = v.Ord
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return stats, err
	}
	rows.Close()

	nowTime := time.Now()
	now := formatISO(nowTime)
	nextOrd := maxOrd + 1
	if nextOrd <= 0 {
		nextOrd = 1
	}
	keyColumn := payload.KeyColumn
	if keyColumn == "" {
		keyColumn = s.cfg.SheetKeyColumn
	}
	incoming := map[string]bool{}

	for _, rawMap := range payload.Rows {
		if rawMap == nil {
			continue
		}
		id := resolveRowID(rawMap, keyColumn)
		incoming[id] = true
		rawBytes, errMarshal := json.Marshal(rawMap)
		if errMarshal != nil {
			continue
		}
		rawMsg := json.RawMessage(rawBytes)
		prev, existed := existing[id]
		nextResult := resultOfMap(rawMap)
		prevResult := ""
		if existed {
			prevResult = resultOfRaw(prev.Raw)
		}
		resultChanged := !existed || prevResult != nextResult

		var record *Vehicle
		if existed {
			cp := *prev
			record = &cp
			record.Raw = rawMsg
			record.UpdatedAt = now
			if resultChanged {
				if holdMs > 0 {
					va := addMillisISO(nowTime, holdMs)
					record.VisibleAfter = &va
					stats.Held++
				} else {
					record.VisibleAfter = nil
				}
			}
			if err := updateVehicle(tx, record); err != nil {
				return stats, err
			}
			stats.Updated++
		} else {
			record = &Vehicle{
				ID:          id,
				Raw:         rawMsg,
				Status:      "pending",
				CalledCount: 0,
				Evaluation:  nil,
				CreatedAt:   now,
				UpdatedAt:   now,
				Ord:         nextOrd,
			}
			nextOrd++
			if holdMs > 0 {
				va := addMillisISO(nowTime, holdMs)
				record.VisibleAfter = &va
				stats.Held++
			}
			if err := insertVehicle(tx, record); err != nil {
				return stats, err
			}
			stats.Created++
		}
	}

	for id := range existing {
		if !incoming[id] {
			if _, err := tx.Exec(`DELETE FROM vehicles WHERE id = ?`, id); err != nil {
				return stats, err
			}
		}
	}
	if len(payload.Headers) > 0 {
		if err := setHeaders(tx, payload.Headers); err != nil {
			return stats, err
		}
	}
	if err := setSetting(tx, "last_sync", now); err != nil {
		return stats, err
	}
	if err := tx.QueryRow(`SELECT COUNT(*) FROM vehicles`).Scan(&stats.Total); err != nil {
		return stats, err
	}
	if err := tx.Commit(); err != nil {
		return stats, err
	}
	return stats, nil
}

func (s *Store) CallVehicle(id, now string) (*Vehicle, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	v, err := scanVehicle(tx.QueryRow(`SELECT `+vehicleColumns+` FROM vehicles WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if v.Status != "done" {
		v.Status = "called"
	}
	v.CalledCount++
	v.LastCalledAt = &now
	if v.PlayRequestedAt != nil {
		clearPlayRequest(v, now)
	}
	v.UpdatedAt = now
	if err := updateVehicle(tx, v); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return v, nil
}

func (s *Store) DoneVehicle(id, now string) (*Vehicle, error) {
	return s.mutateVehicle(id, func(v *Vehicle) {
		v.Status = "done"
		v.DoneAt = &now
		v.UpdatedAt = now
	})
}

func (s *Store) ResetVehicle(id, now string) (*Vehicle, error) {
	return s.mutateVehicle(id, func(v *Vehicle) {
		v.Status = "pending"
		v.UpdatedAt = now
	})
}

func (s *Store) mutateVehicle(id string, fn func(*Vehicle)) (*Vehicle, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	v, err := scanVehicle(tx.QueryRow(`SELECT `+vehicleColumns+` FROM vehicles WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	fn(v)
	if err := updateVehicle(tx, v); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return v, nil
}

func (s *Store) PlayVehicle(id string, target *string, now string) (v *Vehicle, playID string, duplicate bool, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", false, err
	}
	defer tx.Rollback()
	v, err = scanVehicle(tx.QueryRow(`SELECT `+vehicleColumns+` FROM vehicles WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, ErrNotFound
	}
	if err != nil {
		return nil, "", false, err
	}
	alreadyPending := v.PlayRequestedAt != nil && v.PlayedAt == nil &&
		(v.PlayTargetDevice == nil || sameStringPtr(v.PlayTargetDevice, target))
	if alreadyPending {
		if err := tx.Commit(); err != nil {
			return nil, "", false, err
		}
		return v, "", true, nil
	}
	playID = "play-" + randomID(10)
	v.PlayRequestedAt = &now
	v.PlayTargetDevice = target
	v.PlayRequestID = &playID
	v.PlayedAt = nil
	v.PlayResult = nil
	v.PlayError = nil
	v.UpdatedAt = now
	if err := updateVehicle(tx, v); err != nil {
		return nil, "", false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", false, err
	}
	return v, playID, false, nil
}

func (s *Store) PlayedVehicle(id string, success bool, errMsg, now string) (*Vehicle, error) {
	return s.mutateVehicle(id, func(v *Vehicle) {
		v.PlayedAt = &now
		result := "success"
		if !success {
			result = "failed"
		}
		v.PlayResult = &result
		v.PlayError = nonEmptyPtr(errMsg)
		clearPlayRequest(v, now)
	})
}

func (s *Store) ListCommands(pendingOnly bool) ([]Command, error) {
	q := `SELECT id, type, plate, gagal, target_device, created_at, done_at, result, error, ord FROM commands`
	if pendingOnly {
		q += ` WHERE done_at IS NULL OR done_at = ''`
	}
	q += ` ORDER BY ord ASC`
	rows, err := s.db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Command{}
	for rows.Next() {
		cmd, err := scanCommand(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *cmd)
	}
	return out, rows.Err()
}

func scanCommand(r rowScanner) (*Command, error) {
	var c Command
	var gagal int
	var target, done, result, errText sql.NullString
	err := r.Scan(&c.ID, &c.Type, &c.Plate, &gagal, &target, &c.CreatedAt, &done, &result, &errText, &c.Ord)
	if err != nil {
		return nil, err
	}
	c.Gagal = gagal != 0
	c.TargetDevice = nullStrPtr(target)
	c.DoneAt = nullStrPtr(done)
	c.Result = nullStrPtr(result)
	c.Error = nullStrPtr(errText)
	return &c, nil
}

func (s *Store) CreateCommand(cmdType, plate string, gagal bool, target *string, now string) (*Command, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var maxOrd int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(ord), 0) FROM commands`).Scan(&maxOrd); err != nil {
		return nil, err
	}
	g := 0
	if gagal {
		g = 1
	}
	c := &Command{
		ID:           "cmd-" + randomID(8),
		Type:         cmdType,
		Plate:        plate,
		Gagal:        gagal,
		TargetDevice: target,
		CreatedAt:    now,
		Ord:          maxOrd + 1,
	}
	_, err = tx.Exec(`INSERT INTO commands(id, type, plate, gagal, target_device, created_at, done_at, result, error, ord)
		VALUES(?, ?, ?, ?, ?, ?, NULL, NULL, NULL, ?)`, c.ID, c.Type, c.Plate, g, argStrPtr(c.TargetDevice), c.CreatedAt, c.Ord)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) MarkCommandDone(id string, success bool, errMsg, now string) (*Command, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	c, err := scanCommand(tx.QueryRow(`SELECT id, type, plate, gagal, target_device, created_at, done_at, result, error, ord FROM commands WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.DoneAt = &now
	result := "success"
	if !success {
		result = "failed"
	}
	c.Result = &result
	c.Error = nonEmptyPtr(errMsg)
	if _, err := tx.Exec(`UPDATE commands SET done_at = ?, result = ?, error = ? WHERE id = ?`, now, result, argStrPtr(c.Error), id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) RegisterDevice(id, name, now string) (*Device, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var existingCreated sql.NullString
	err = tx.QueryRow(`SELECT created_at FROM devices WHERE id = ?`, id).Scan(&existingCreated)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	createdAt := now
	if existingCreated.Valid && existingCreated.String != "" {
		createdAt = existingCreated.String
	}
	_, err = tx.Exec(`INSERT INTO devices(id, name, last_seen, created_at) VALUES(?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, last_seen = excluded.last_seen`, id, name, now, createdAt)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Device{ID: id, Name: name, LastSeen: now, CreatedAt: createdAt}, nil
}

func (s *Store) ListDevices(now time.Time) ([]Device, error) {
	rows, err := s.db.Query(`SELECT id, name, last_seen, created_at FROM devices ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.Name, &d.LastSeen, &d.CreatedAt); err != nil {
			return nil, err
		}
		if t, err := parseISOTime(d.LastSeen); err == nil {
			d.Online = now.Sub(t) < 90*time.Second
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) ClearQueue(now string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM commands WHERE done_at IS NULL OR done_at = ''`); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE vehicles SET
		play_requested_at = NULL, play_target_device = NULL, play_request_id = NULL,
		play_result = NULL, play_error = NULL, updated_at = ?
		WHERE play_requested_at IS NOT NULL AND (played_at IS NULL OR played_at = '')`, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ClearAll() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM vehicles`,
		`DELETE FROM commands`,
		`DELETE FROM devices`,
		`DELETE FROM settings WHERE key != 'legacy_imported'`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	if err := setHeaders(tx, []string{}); err != nil {
		return err
	}
	if err := setSetting(tx, "paused", "false"); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetEvaluation(id string, evaluation json.RawMessage, now string) (*Vehicle, error) {
	return s.mutateVehicle(id, func(v *Vehicle) {
		v.Evaluation = evaluation
		v.UpdatedAt = now
	})
}

type legacyState struct {
	Headers  []string                     `json:"headers"`
	Rows     map[string]json.RawMessage   `json:"rows"`
	Order    []string                     `json:"order"`
	LastSync *string                      `json:"lastSync"`
	Commands []Command                    `json:"commands"`
	Devices  map[string]Device            `json:"devices"`
	Paused   bool                         `json:"paused"`
}

func (s *Store) importLegacyIfNeeded(path string) error {
	if _, ok, err := getSetting(s.db, "legacy_imported"); err != nil {
		return err
	} else if ok {
		return nil
	}
	markImported := func() error { return setSetting(s.db, "legacy_imported", "1") }
	if path == "" {
		return markImported()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return markImported()
		}
		return markImported()
	}
	var legacy legacyState
	if err := json.Unmarshal(data, &legacy); err != nil {
		return markImported()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if legacy.Headers != nil {
		if err := setHeaders(tx, legacy.Headers); err != nil {
			return err
		}
	}
	if legacy.LastSync != nil {
		if err := setSetting(tx, "last_sync", *legacy.LastSync); err != nil {
			return err
		}
	}
	if legacy.Paused {
		if err := setSetting(tx, "paused", "true"); err != nil {
			return err
		}
	} else {
		if err := setSetting(tx, "paused", "false"); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	nextOrd := int64(1)
	insertFrom := func(id string, raw json.RawMessage) error {
		if seen[id] {
			return nil
		}
		var v Vehicle
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil
		}
		if v.ID == "" {
			v.ID = id
		}
		if len(v.Raw) == 0 || string(v.Raw) == "null" {
			v.Raw = json.RawMessage("{}")
		}
		if v.Status == "" {
			v.Status = "pending"
		}
		v.Ord = nextOrd
		nextOrd++
		seen[id] = true
		return insertVehicle(tx, &v)
	}
	for _, id := range legacy.Order {
		if raw, ok := legacy.Rows[id]; ok {
			if err := insertFrom(id, raw); err != nil {
				return err
			}
		}
	}
	remainingIDs := make([]string, 0, len(legacy.Rows))
	for id := range legacy.Rows {
		if !seen[id] {
			remainingIDs = append(remainingIDs, id)
		}
	}
	sort.Strings(remainingIDs)
	for _, id := range remainingIDs {
		if err := insertFrom(id, legacy.Rows[id]); err != nil {
			return err
		}
	}
	for i, c := range legacy.Commands {
		g := 0
		if c.Gagal {
			g = 1
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO commands(id, type, plate, gagal, target_device, created_at, done_at, result, error, ord)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.ID, c.Type, c.Plate, g, argStrPtr(c.TargetDevice), c.CreatedAt,
			argStrPtr(c.DoneAt), argStrPtr(c.Result), argStrPtr(c.Error), i+1); err != nil {
			return err
		}
	}
	for id, d := range legacy.Devices {
		if d.ID == "" {
			d.ID = id
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO devices(id, name, last_seen, created_at) VALUES(?, ?, ?, ?)`,
			d.ID, d.Name, d.LastSeen, d.CreatedAt); err != nil {
			return err
		}
	}
	if err := setSetting(tx, "legacy_imported", "1"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Printf("[store] imported legacy JSON from %s", path)
	return nil
}

func debugStoreError(context string, err error) {
	if err != nil {
		log.Printf("[store] %s: %v", context, err)
	}
}

var _ = fmt.Sprintf

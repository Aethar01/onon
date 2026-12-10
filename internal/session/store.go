// Package session manages onon's SQLite session store: per-document reading
// state, recent files, marks, prompt history, window tabs, jump lists,
// persisted settings, keybinding overrides, and plugin KV storage.
package session

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"onon/internal/paths"

	_ "modernc.org/sqlite"
)

// ErrUnavailable reports that no session database path could be determined.
var ErrUnavailable = errors.New("plugin storage is unavailable; no session database location could be determined")

// DocumentSession is the saved reading position and view state for a document.
type DocumentSession struct {
	Page            int
	ScrollX         float64
	ScrollY         float64
	AnchorPage      int
	AnchorX         float64
	AnchorY         float64
	AnchorValid     bool
	Zoom            float64
	FitMode         string
	RenderMode      string
	Rotation        float64
	DualPage        bool
	FirstPageOffset bool
	StatusBarShown  bool
	AltColors       bool
}

// DocumentMark is a named position within a document.
type DocumentMark struct {
	Page        int
	ScrollX     float64
	ScrollY     float64
	AnchorPage  int
	AnchorX     float64
	AnchorY     float64
	AnchorValid bool
}

// RecentFileEntry is a recent document path paired with its saved page, if any.
type RecentFileEntry struct {
	Path       string
	Page       int
	HasSession bool
}

// WindowTabs is a window's tabs as it closed: the documents open in them,
// in order, and the index of the one shown.
type WindowTabs struct {
	Paths  []string `json:"paths"`
	Active int      `json:"active"`
}

// JumpEntry is a place in a document the jump list goes back to, kept
// from one run of onon to the next.
type JumpEntry struct {
	Path string
	DocumentMark
}

const (
	windowTabsSetting = "window_tabs"
	jumpListSetting   = "jump_list"
	jumpListLimit     = 1000
)

// Store wraps a lazily opened SQLite connection. PathFunc determines where
// the database lives; when nil, paths.SessionDatabasePath is used.
type pendingSessionKey struct {
	dbPath  string
	docPath string
}

type Store struct {
	PathFunc func() string

	mu   sync.Mutex
	path string
	db   *sql.DB

	writeMu            sync.Mutex
	writeCh            chan func()
	workerDone         chan struct{}
	pending            atomic.Int64
	coalescedSessions  map[pendingSessionKey]DocumentSession
	sessionFlushQueued bool
	coalescedJumps     map[string]string
	jumpFlushQueued    bool
}

// Default is the process-wide session store backed by paths.SessionDatabasePath.
var Default = &Store{}

func (st *Store) dbPath() string {
	if st.PathFunc != nil {
		return st.PathFunc()
	}
	return paths.SessionDatabasePath()
}

// ensureWorkerLocked starts the ordered background writer goroutine if needed.
// Caller must hold st.writeMu.
func (st *Store) ensureWorkerLocked() chan func() {
	if st.writeCh == nil {
		ch := make(chan func(), 64)
		done := make(chan struct{})
		st.writeCh = ch
		st.workerDone = done
		go func() {
			defer close(done)
			for task := range ch {
				task()
			}
		}()
	}
	return st.writeCh
}

// EnqueueWrite runs fn asynchronously on the store's single ordered writer
// goroutine against the database path active at enqueue time. Reads and Close
// flush pending writes first so callers always see consistent state.
func (st *Store) EnqueueWrite(fn func(db *sql.DB)) {
	path := st.dbPath()
	if path == "" || fn == nil {
		return
	}
	st.pending.Add(1)
	st.writeMu.Lock()
	ch := st.ensureWorkerLocked()
	st.writeMu.Unlock()
	ch <- func() {
		defer st.pending.Add(-1)
		db, err := st.openForPath(path)
		if err != nil || db == nil {
			return
		}
		fn(db)
	}
}

// Flush blocks until all previously enqueued async writes have completed.
func (st *Store) Flush() {
	if st.pending.Load() == 0 {
		return
	}
	st.writeMu.Lock()
	ch := st.writeCh
	if ch == nil {
		st.writeMu.Unlock()
		return
	}
	done := make(chan struct{})
	ch <- func() { close(done) }
	st.writeMu.Unlock()
	<-done
}

func (st *Store) open() (*sql.DB, error) {
	st.Flush()
	return st.openForPath(st.dbPath())
}

func (st *Store) openForPath(path string) (*sql.DB, error) {
	if path == "" {
		return nil, nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.db != nil && st.path == path {
		return st.db, nil
	}
	st.closeLocked()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initDatabase(db); err != nil {
		db.Close()
		return nil, err
	}
	st.path, st.db = path, db
	return db, nil
}

// Close flushes pending async writes, stops the writer goroutine, and closes
// the underlying SQLite connection if open.
func (st *Store) Close() {
	st.writeMu.Lock()
	ch := st.writeCh
	done := st.workerDone
	st.writeCh = nil
	st.workerDone = nil
	if ch != nil {
		close(ch)
	}
	st.writeMu.Unlock()
	if done != nil {
		<-done
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.closeLocked()
}

func (st *Store) closeLocked() {
	if st.db != nil {
		st.db.Close()
		st.path, st.db = "", nil
	}
}

func (st *Store) GetDocumentSession(path string) (DocumentSession, bool) {
	if path == "" {
		return DocumentSession{}, false
	}
	db, err := st.open()
	if err != nil || db == nil {
		return DocumentSession{}, false
	}
	var s DocumentSession
	err = db.QueryRow(`
		SELECT page, scroll_x, scroll_y, anchor_page, anchor_x, anchor_y, anchor_valid,
		       zoom, fit_mode, render_mode, rotation,
		       dual_page, first_page_offset, status_bar_shown, alt_colors
		FROM document_sessions
		WHERE path = ?
	`, path).Scan(
		&s.Page, &s.ScrollX, &s.ScrollY, &s.AnchorPage, &s.AnchorX, &s.AnchorY, &s.AnchorValid,
		&s.Zoom, &s.FitMode, &s.RenderMode, &s.Rotation,
		&s.DualPage, &s.FirstPageOffset, &s.StatusBarShown, &s.AltColors,
	)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return DocumentSession{}, false
	}
	return s, true
}

func (st *Store) SetDocumentSession(path string, s DocumentSession) error {
	if path == "" {
		return nil
	}
	db, err := st.open()
	if err != nil || db == nil {
		return err
	}
	return execSetDocumentSession(db, path, s)
}

func (st *Store) SetDocumentSessionAsync(path string, s DocumentSession) {
	if path == "" {
		return
	}
	dbPath := st.dbPath()
	if dbPath == "" {
		return
	}
	st.writeMu.Lock()
	if st.coalescedSessions == nil {
		st.coalescedSessions = map[pendingSessionKey]DocumentSession{}
	}
	st.coalescedSessions[pendingSessionKey{dbPath: dbPath, docPath: path}] = s
	if st.sessionFlushQueued {
		st.writeMu.Unlock()
		return
	}
	st.sessionFlushQueued = true
	st.pending.Add(1)
	ch := st.ensureWorkerLocked()
	st.writeMu.Unlock()
	ch <- func() {
		defer st.pending.Add(-1)
		st.writeMu.Lock()
		batch := st.coalescedSessions
		st.coalescedSessions = nil
		st.sessionFlushQueued = false
		st.writeMu.Unlock()
		for k, sess := range batch {
			db, err := st.openForPath(k.dbPath)
			if err != nil || db == nil {
				continue
			}
			_ = execSetDocumentSession(db, k.docPath, sess)
		}
	}
}

func execSetDocumentSession(db *sql.DB, path string, s DocumentSession) error {
	_, err := db.Exec(`
		INSERT INTO document_sessions (
			path, page, scroll_x, scroll_y, anchor_page, anchor_x, anchor_y, anchor_valid,
			zoom, fit_mode, render_mode, rotation,
			dual_page, first_page_offset, status_bar_shown, alt_colors, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, unixepoch())
		ON CONFLICT(path) DO UPDATE SET
			page = excluded.page,
			scroll_x = excluded.scroll_x,
			scroll_y = excluded.scroll_y,
			anchor_page = excluded.anchor_page,
			anchor_x = excluded.anchor_x,
			anchor_y = excluded.anchor_y,
			anchor_valid = excluded.anchor_valid,
			zoom = excluded.zoom,
			fit_mode = excluded.fit_mode,
			render_mode = excluded.render_mode,
			rotation = excluded.rotation,
			dual_page = excluded.dual_page,
			first_page_offset = excluded.first_page_offset,
			status_bar_shown = excluded.status_bar_shown,
			alt_colors = excluded.alt_colors,
			updated_at = excluded.updated_at
	`, path, s.Page, s.ScrollX, s.ScrollY, s.AnchorPage, s.AnchorX, s.AnchorY, s.AnchorValid, s.Zoom, s.FitMode, s.RenderMode, s.Rotation, s.DualPage, s.FirstPageOffset, s.StatusBarShown, s.AltColors)
	return err
}

func (st *Store) RecordRecentFile(path string, maxEntries int) error {
	if maxEntries < 1 || path == "" {
		return nil
	}
	db, err := st.open()
	if err != nil || db == nil {
		return err
	}
	return execRecordRecentFile(db, path, maxEntries)
}

func (st *Store) RecordRecentFileAsync(path string, maxEntries int) {
	if maxEntries < 1 || path == "" {
		return
	}
	st.EnqueueWrite(func(db *sql.DB) {
		_ = execRecordRecentFile(db, path, maxEntries)
	})
}

func execRecordRecentFile(db *sql.DB, path string, maxEntries int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`
		INSERT INTO recent_files (path, updated_at)
		VALUES (?, MAX(?, (SELECT COALESCE(MAX(updated_at), 0) + 1 FROM recent_files)))
		ON CONFLICT(path) DO UPDATE SET updated_at = excluded.updated_at
	`, path, time.Now().UnixNano()); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err = tx.Exec(`
		DELETE FROM recent_files
		WHERE path NOT IN (
			SELECT path
			FROM recent_files
			ORDER BY updated_at DESC, path ASC
			LIMIT ?
		)
	`, maxEntries); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (st *Store) RecentFilesWithSessions(maxEntries int) []RecentFileEntry {
	if maxEntries < 1 {
		return nil
	}
	db, err := st.open()
	if err != nil || db == nil {
		return nil
	}
	rows, err := db.Query(`
		SELECT r.path, s.page
		FROM recent_files r
		LEFT JOIN document_sessions s ON s.path = r.path
		ORDER BY r.updated_at DESC, r.path ASC
		LIMIT ?
	`, maxEntries)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var entries []RecentFileEntry
	for rows.Next() {
		var path string
		var page sql.NullInt64
		if err := rows.Scan(&path, &page); err == nil {
			entries = append(entries, RecentFileEntry{
				Path:       path,
				Page:       int(page.Int64),
				HasSession: page.Valid,
			})
		}
	}
	return entries
}

func (st *Store) RecentFiles(limit int) []string {
	if limit < 1 {
		return nil
	}
	db, err := st.open()
	if err != nil || db == nil {
		return nil
	}
	rows, err := db.Query(`
		SELECT path
		FROM recent_files
		ORDER BY updated_at DESC, path ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	paths := []string{}
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err == nil {
			paths = append(paths, path)
		}
	}
	return paths
}

func (st *Store) SetLastWindowTabs(w WindowTabs) error {
	if len(w.Paths) < 2 {
		return st.SetSetting(windowTabsSetting, "")
	}
	data, err := json.Marshal(w)
	if err != nil {
		return err
	}
	return st.SetSetting(windowTabsSetting, string(data))
}

func (st *Store) LastWindowTabs() (WindowTabs, bool) {
	value, err := st.GetSetting(windowTabsSetting)
	if err != nil || value == "" {
		return WindowTabs{}, false
	}
	var w WindowTabs
	if json.Unmarshal([]byte(value), &w) != nil || len(w.Paths) < 2 {
		return WindowTabs{}, false
	}
	w.Active = min(max(w.Active, 0), len(w.Paths)-1)
	return w, true
}

func (st *Store) SetJumpList(entries []JumpEntry) error {
	if len(entries) > jumpListLimit {
		entries = entries[len(entries)-jumpListLimit:]
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	return st.SetSetting(jumpListSetting, string(data))
}

func (st *Store) SetJumpListAsync(entries []JumpEntry) {
	if len(entries) > jumpListLimit {
		entries = entries[len(entries)-jumpListLimit:]
	}
	dbPath := st.dbPath()
	if dbPath == "" {
		return
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return
	}
	st.writeMu.Lock()
	if st.coalescedJumps == nil {
		st.coalescedJumps = map[string]string{}
	}
	st.coalescedJumps[dbPath] = string(data)
	if st.jumpFlushQueued {
		st.writeMu.Unlock()
		return
	}
	st.jumpFlushQueued = true
	st.pending.Add(1)
	ch := st.ensureWorkerLocked()
	st.writeMu.Unlock()
	ch <- func() {
		defer st.pending.Add(-1)
		st.writeMu.Lock()
		batch := st.coalescedJumps
		st.coalescedJumps = nil
		st.jumpFlushQueued = false
		st.writeMu.Unlock()
		now := time.Now().UnixNano()
		for p, value := range batch {
			db, err := st.openForPath(p)
			if err != nil || db == nil {
				continue
			}
			_, _ = db.Exec(`
				INSERT INTO settings (name, value, updated_at)
				VALUES (?, ?, ?)
				ON CONFLICT(name) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
			`, jumpListSetting, value, now)
		}
	}
}

func (st *Store) JumpList() []JumpEntry {
	value, err := st.GetSetting(jumpListSetting)
	if err != nil || value == "" {
		return nil
	}
	var entries []JumpEntry
	if json.Unmarshal([]byte(value), &entries) != nil {
		return nil
	}
	return entries
}

func (st *Store) AddPromptHistory(kind, entry string, limit int) error {
	if kind == "" || entry == "" || limit < 1 {
		return nil
	}
	db, err := st.open()
	if err != nil || db == nil {
		return err
	}
	return execAddPromptHistory(db, kind, entry, limit)
}

func (st *Store) AddPromptHistoryAsync(kind, entry string, limit int) {
	if kind == "" || entry == "" || limit < 1 {
		return
	}
	st.EnqueueWrite(func(db *sql.DB) {
		_ = execAddPromptHistory(db, kind, entry, limit)
	})
}

func execAddPromptHistory(db *sql.DB, kind, entry string, limit int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`
		INSERT INTO prompt_history (kind, entry, updated_at)
		VALUES (?, ?, MAX(?, (SELECT COALESCE(MAX(updated_at), 0) + 1 FROM prompt_history WHERE kind = ?)))
		ON CONFLICT(kind, entry) DO UPDATE SET updated_at = excluded.updated_at
	`, kind, entry, time.Now().UnixNano(), kind); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err = tx.Exec(`
		DELETE FROM prompt_history
		WHERE kind = ? AND entry NOT IN (
			SELECT entry FROM prompt_history WHERE kind = ? ORDER BY updated_at DESC LIMIT ?
		)
	`, kind, kind, limit); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (st *Store) PromptHistory(kind string, limit int) []string {
	db, err := st.open()
	if err != nil || db == nil || limit < 1 {
		return nil
	}
	rows, err := db.Query(`SELECT entry FROM prompt_history WHERE kind = ? ORDER BY updated_at DESC LIMIT ?`, kind, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var entries []string
	for rows.Next() {
		var entry string
		if rows.Scan(&entry) == nil {
			entries = append(entries, entry)
		}
	}
	return entries
}

func (st *Store) SetDocumentMark(path, name string, mark DocumentMark) error {
	if path == "" || name == "" {
		return nil
	}
	db, err := st.open()
	if err != nil || db == nil {
		return err
	}
	_, err = db.Exec(`
		INSERT INTO document_marks (
			path, name, page, scroll_x, scroll_y, anchor_page, anchor_x, anchor_y, anchor_valid, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(path, name) DO UPDATE SET
			page = excluded.page,
			scroll_x = excluded.scroll_x,
			scroll_y = excluded.scroll_y,
			anchor_page = excluded.anchor_page,
			anchor_x = excluded.anchor_x,
			anchor_y = excluded.anchor_y,
			anchor_valid = excluded.anchor_valid,
			updated_at = excluded.updated_at
	`, path, name, mark.Page, mark.ScrollX, mark.ScrollY, mark.AnchorPage, mark.AnchorX, mark.AnchorY, mark.AnchorValid, time.Now().UnixNano())
	return err
}

func (st *Store) GetDocumentMark(path, name string) (DocumentMark, bool) {
	if path == "" || name == "" {
		return DocumentMark{}, false
	}
	db, err := st.open()
	if err != nil || db == nil {
		return DocumentMark{}, false
	}
	var mark DocumentMark
	err = db.QueryRow(`
		SELECT page, scroll_x, scroll_y, anchor_page, anchor_x, anchor_y, anchor_valid
		FROM document_marks
		WHERE path = ? AND name = ?
	`, path, name).Scan(&mark.Page, &mark.ScrollX, &mark.ScrollY, &mark.AnchorPage, &mark.AnchorX, &mark.AnchorY, &mark.AnchorValid)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return DocumentMark{}, false
	}
	return mark, true
}

func (st *Store) GetSetting(name string) (string, error) {
	db, err := st.open()
	if err != nil || db == nil {
		return "", err
	}
	var value string
	err = db.QueryRow(`SELECT value FROM settings WHERE name = ?`, name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func (st *Store) SetSetting(name, value string) error {
	db, err := st.open()
	if err != nil {
		return err
	}
	if db == nil {
		return errors.New("no data directory to keep settings in")
	}
	_, err = db.Exec(`
		INSERT INTO settings (name, value, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`, name, value, time.Now().UnixNano())
	return err
}

func (st *Store) StoredKeyBindings() (map[string]string, error) {
	db, err := st.open()
	if err != nil || db == nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT key, action FROM key_bindings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bindings := map[string]string{}
	for rows.Next() {
		var key, action string
		if err := rows.Scan(&key, &action); err != nil {
			return nil, err
		}
		bindings[key] = action
	}
	return bindings, rows.Err()
}

func (st *Store) StoreKeyBindings(changes map[string]string) error {
	db, err := st.open()
	if err != nil {
		return err
	}
	if db == nil {
		return errors.New("no data directory to keep keybindings in")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UnixNano()
	for key, action := range changes {
		if _, err := tx.Exec(`
			INSERT INTO key_bindings (key, action, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET action = excluded.action, updated_at = excluded.updated_at
		`, key, action, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (st *Store) DeleteStoredKeyBindings(keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	db, err := st.open()
	if err != nil || db == nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	for _, key := range keys {
		if _, err := tx.Exec(`DELETE FROM key_bindings WHERE key = ?`, key); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (st *Store) GetPluginValue(pluginID, key string) ([]byte, bool, error) {
	db, err := st.open()
	if err != nil || db == nil {
		return nil, false, err
	}
	var data []byte
	err = db.QueryRow(`SELECT value FROM plugin_storage WHERE plugin_id = ? AND key = ?`, pluginID, key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return data, err == nil, err
}

func (st *Store) SetPluginValue(pluginID, key string, data []byte) error {
	db, err := st.open()
	if err != nil {
		return err
	}
	if db == nil {
		return ErrUnavailable
	}
	_, err = db.Exec(`
		INSERT INTO plugin_storage (plugin_id, key, value) VALUES (?, ?, ?)
		ON CONFLICT(plugin_id, key) DO UPDATE SET value = excluded.value
	`, pluginID, key, data)
	return err
}

func (st *Store) DeletePluginValue(pluginID, key string) error {
	db, err := st.open()
	if err != nil {
		return err
	}
	if db == nil {
		return ErrUnavailable
	}
	_, err = db.Exec(`DELETE FROM plugin_storage WHERE plugin_id = ? AND key = ?`, pluginID, key)
	return err
}

func (st *Store) PluginKeys(pluginID string) ([]string, error) {
	db, err := st.open()
	if err != nil || db == nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT key FROM plugin_storage WHERE plugin_id = ? ORDER BY key`, pluginID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func initDatabase(db *sql.DB) error {
	if _, err := db.Exec(`PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL; PRAGMA busy_timeout = 5000`); err != nil {
		return err
	}
	var version int
	_ = db.QueryRow(`PRAGMA user_version`).Scan(&version)
	if version >= 1 {
		return nil
	}
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS document_sessions (
			path TEXT PRIMARY KEY,
			page INTEGER NOT NULL,
			scroll_x REAL NOT NULL,
			scroll_y REAL NOT NULL,
			anchor_page INTEGER NOT NULL DEFAULT 0,
			anchor_x REAL NOT NULL DEFAULT 0,
			anchor_y REAL NOT NULL DEFAULT 0,
			anchor_valid INTEGER NOT NULL DEFAULT 0,
			zoom REAL NOT NULL,
			fit_mode TEXT NOT NULL,
			render_mode TEXT NOT NULL,
			rotation REAL NOT NULL,
			dual_page INTEGER NOT NULL,
			first_page_offset INTEGER NOT NULL,
			status_bar_shown INTEGER NOT NULL,
			alt_colors INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS recent_files (
			path TEXT PRIMARY KEY,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS document_marks (
			path TEXT NOT NULL,
			name TEXT NOT NULL,
			page INTEGER NOT NULL,
			scroll_x REAL NOT NULL,
			scroll_y REAL NOT NULL,
			anchor_page INTEGER NOT NULL,
			anchor_x REAL NOT NULL,
			anchor_y REAL NOT NULL,
			anchor_valid INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (path, name)
		)`,
		`CREATE TABLE IF NOT EXISTS prompt_history (
			kind TEXT NOT NULL,
			entry TEXT NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (kind, entry)
		)`,
		`CREATE TABLE IF NOT EXISTS settings (
			name TEXT PRIMARY KEY,
			value TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS key_bindings (
			key TEXT PRIMARY KEY,
			action TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS plugin_storage (
			plugin_id TEXT NOT NULL,
			key TEXT NOT NULL,
			value BLOB NOT NULL,
			PRIMARY KEY (plugin_id, key)
		)`,
	} {
		if _, err := db.Exec(ddl); err != nil {
			return err
		}
	}
	for _, stmt := range []string{
		`ALTER TABLE document_sessions ADD COLUMN anchor_page INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE document_sessions ADD COLUMN anchor_x REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE document_sessions ADD COLUMN anchor_y REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE document_sessions ADD COLUMN anchor_valid INTEGER NOT NULL DEFAULT 0`,
	} {
		if _, err := db.Exec(stmt); err != nil && !isDuplicateColumnError(err) {
			return err
		}
	}
	_, err := db.Exec(`PRAGMA user_version = 1`)
	return err
}

func isDuplicateColumnError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate column")
}

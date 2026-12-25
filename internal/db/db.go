package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

const sqliteDriverName = "sqlite"

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS configs (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL DEFAULT '',
		updated_at DATETIME NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS sessions (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		cwd TEXT NOT NULL DEFAULT '',
		source TEXT NOT NULL DEFAULT 'cli',
		created_at DATETIME NOT NULL,
		updated_at DATETIME NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS messages (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		role TEXT NOT NULL,
		content TEXT NOT NULL,
		created_at DATETIME NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_messages_session ON messages(session_id, id)`,
	`CREATE TABLE IF NOT EXISTS long_term_memories (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		fact TEXT NOT NULL,
		category TEXT NOT NULL DEFAULT 'general',
		created_at DATETIME NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS session_summaries (
		session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
		source TEXT NOT NULL DEFAULT '',
		summary TEXT NOT NULL DEFAULT '',
		message_count INTEGER NOT NULL DEFAULT 0,
		updated_at DATETIME NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_sessions_cwd ON sessions(cwd, updated_at)`,
	`CREATE TABLE IF NOT EXISTS visual_memories (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at DATETIME NOT NULL,
		source TEXT NOT NULL,
		source_label TEXT NOT NULL DEFAULT '',
		source_path TEXT NOT NULL DEFAULT '',
		session_id TEXT NOT NULL DEFAULT '',
		question TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL,
		image_file TEXT NOT NULL,
		image_bytes INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE INDEX IF NOT EXISTS idx_visual_memories_source ON visual_memories(source, id)`,
	`CREATE TABLE IF NOT EXISTS character_state (
		scope TEXT PRIMARY KEY,
		mood TEXT NOT NULL DEFAULT 'netral',
		mood_reason TEXT NOT NULL DEFAULT '',
		mood_updated_at INTEGER NOT NULL DEFAULT 0,
		closeness INTEGER NOT NULL DEFAULT 50,
		running_jokes TEXT NOT NULL DEFAULT '[]',
		learned_style TEXT NOT NULL DEFAULT '[]',
		updated_at INTEGER NOT NULL DEFAULT 0
	)`,
	`INSERT OR IGNORE INTO character_state (
		scope, mood, mood_reason, mood_updated_at, closeness, running_jokes, learned_style, updated_at
	) VALUES (
		'owner', 'netral', '', CAST(strftime('%s','now') AS INTEGER), 50, '[]', '[]', CAST(strftime('%s','now') AS INTEGER)
	)`,
}

func DefaultPath() (string, error) {
	if base := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); base != "" {
		return filepath.Join(base, "kiara-agent", "agent.db"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".local", "share", "kiara-agent", "agent.db"), nil
}

func Open(ctx context.Context, path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}

	dsn := buildDSN(path)
	conn, err := sql.Open(sqliteDriverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)
	conn.SetConnMaxLifetime(0)

	if err := conn.PingContext(ctx); err != nil {
		conn.Close()
		return nil, fmt.Errorf("connect database: %w", err)
	}

	if err := applyPragmas(ctx, conn); err != nil {
		conn.Close()
		return nil, err
	}

	if err := migrate(ctx, conn); err != nil {
		conn.Close()
		return nil, err
	}

	if err := os.Chmod(path, 0o600); err != nil {
		conn.Close()
		return nil, fmt.Errorf("secure database file: %w", err)
	}

	return conn, nil
}

func buildDSN(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		absolute = path
	}
	uri := url.URL{Scheme: "file", Path: absolute}
	query := uri.Query()
	query.Set("_pragma", "busy_timeout(5000)")
	query.Add("_pragma", "journal_mode(WAL)")
	query.Add("_pragma", "synchronous(NORMAL)")
	query.Add("_pragma", "foreign_keys(ON)")
	uri.RawQuery = query.Encode()
	return uri.String()
}

func applyPragmas(ctx context.Context, conn *sql.DB) error {
	pragmas := []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
	}
	for _, pragma := range pragmas {
		if _, err := conn.ExecContext(ctx, pragma); err != nil {
			return fmt.Errorf("apply %q: %w", pragma, err)
		}
	}
	return nil
}

func migrate(ctx context.Context, conn *sql.DB) error {
	for _, statement := range schemaStatements {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("run migration: %w", err)
		}
	}
	return nil
}

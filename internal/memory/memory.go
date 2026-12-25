package memory

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Session struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Cwd          string `json:"cwd"`
	Source       string `json:"source"`
	MessageCount int    `json:"message_count"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

type Message struct {
	ID        int64  `json:"id"`
	SessionID string `json:"session_id"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt string `json:"created_at"`
}

type Memory struct {
	ID        int64  `json:"id"`
	Fact      string `json:"fact"`
	Category  string `json:"category"`
	CreatedAt string `json:"created_at"`
}

type SessionSummary struct {
	SessionID    string `json:"session_id"`
	Source       string `json:"source"`
	Summary      string `json:"summary"`
	MessageCount int    `json:"message_count"`
	UpdatedAt    string `json:"updated_at"`
}

type Store struct {
	db       *sql.DB
	dedupeMu sync.Mutex
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

func NewSessionID() (string, error) {
	buffer := make([]byte, 6)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}
	return hex.EncodeToString(buffer), nil
}

func (s *Store) CreateSession(ctx context.Context, name, cwd, source string) (Session, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = defaultSessionName(cwd)
	}
	if source == "" {
		source = "cli"
	}

	now := timestamp()
	for attempt := 0; attempt < 3; attempt++ {
		id, err := NewSessionID()
		if err != nil {
			return Session{}, err
		}
		_, err = s.db.ExecContext(ctx, `
			INSERT INTO sessions (id, name, cwd, source, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			id, name, cwd, source, now, now,
		)
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				continue
			}
			return Session{}, fmt.Errorf("create session: %w", err)
		}
		return Session{
			ID:        id,
			Name:      name,
			Cwd:       cwd,
			Source:    source,
			CreatedAt: now,
			UpdatedAt: now,
		}, nil
	}
	return Session{}, errors.New("create session: could not allocate a unique id")
}

func (s *Store) OpenForCwd(ctx context.Context, cwd, source string) (Session, error) {
	if source == "" {
		source = "cli"
	}
	session, found, err := s.latestByCwd(ctx, cwd, source)
	if err != nil {
		return Session{}, err
	}
	if found {
		return session, nil
	}
	return s.CreateSession(ctx, defaultSessionName(cwd), cwd, source)
}

func (s *Store) Session(ctx context.Context, id string) (Session, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.name, s.cwd, s.source, s.created_at, s.updated_at,
		       (SELECT COUNT(*) FROM messages m WHERE m.session_id = s.id)
		FROM sessions s WHERE s.id = ?`, id)
	return scanSession(row)
}

func (s *Store) EnsureExternalSession(ctx context.Context, id, source string) (Session, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if !validExternalSessionID(id) {
		return Session{}, fmt.Errorf("invalid external session id %q", id)
	}
	if source == "" {
		source = "external"
	}

	session, err := s.Session(ctx, id)
	if err == nil {
		return session, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Session{}, err
	}

	now := timestamp()
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO sessions (id, name, cwd, source, created_at, updated_at)
		VALUES (?, ?, '', ?, ?, ?)`, id, id, source, now, now); err != nil {
		return Session{}, fmt.Errorf("create external session: %w", err)
	}
	return s.Session(ctx, id)
}

func validExternalSessionID(id string) bool {
	if len(id) < 3 || len(id) > 64 {
		return false
	}
	for index, char := range id {
		switch {
		case char >= 'a' && char <= 'z':
		case char >= '0' && char <= '9':
		case (char == '-' || char == ':') && index > 0:
		default:
			return false
		}
	}
	return true
}

func IsExternalSessionID(id string) bool {
	return validExternalSessionID(strings.ToLower(strings.TrimSpace(id)))
}

func (s *Store) ResolveSession(ctx context.Context, reference string) (Session, error) {
	reference = strings.ToLower(strings.TrimSpace(reference))
	if reference == "" {
		return Session{}, errors.New("session id is required")
	}

	session, err := s.Session(ctx, reference)
	if err == nil {
		return session, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Session{}, err
	}

	if len(reference) < 4 || !isHex(reference) {
		return Session{}, fmt.Errorf("session %q not found", reference)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.name, s.cwd, s.source, s.created_at, s.updated_at,
		       (SELECT COUNT(*) FROM messages m WHERE m.session_id = s.id)
		FROM sessions s WHERE s.id LIKE ? ORDER BY s.updated_at DESC LIMIT 2`,
		reference+"%",
	)
	if err != nil {
		return Session{}, fmt.Errorf("resolve session: %w", err)
	}
	defer rows.Close()

	var matches []Session
	for rows.Next() {
		match, err := scanSession(rows)
		if err != nil {
			return Session{}, err
		}
		matches = append(matches, match)
	}
	if err := rows.Err(); err != nil {
		return Session{}, fmt.Errorf("resolve session: %w", err)
	}

	switch len(matches) {
	case 0:
		return Session{}, fmt.Errorf("session %q not found", reference)
	case 1:
		return matches[0], nil
	default:
		return Session{}, fmt.Errorf("session prefix %q is ambiguous", reference)
	}
}

func (s *Store) Sessions(ctx context.Context, limit int) ([]Session, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.name, s.cwd, s.source, s.created_at, s.updated_at,
		       (SELECT COUNT(*) FROM messages m WHERE m.session_id = s.id)
		FROM sessions s ORDER BY s.updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()

	sessions := make([]Session, 0, 16)
	for rows.Next() {
		session, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	return sessions, nil
}

func (s *Store) AddMessage(ctx context.Context, sessionID, role, content string) (Message, error) {
	now := timestamp()
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO messages (session_id, role, content, created_at) VALUES (?, ?, ?, ?)`,
		sessionID, role, content, now,
	)
	if err != nil {
		return Message{}, fmt.Errorf("add message: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Message{}, fmt.Errorf("add message: %w", err)
	}
	if err := s.Touch(ctx, sessionID); err != nil {
		return Message{}, err
	}
	return Message{ID: id, SessionID: sessionID, Role: role, Content: content, CreatedAt: now}, nil
}

func (s *Store) RecentMessages(ctx context.Context, sessionID string, limit int) ([]Message, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, session_id, role, content, created_at
		FROM messages WHERE session_id = ? ORDER BY id DESC LIMIT ?`, sessionID, limit)
	if err != nil {
		return nil, fmt.Errorf("load messages: %w", err)
	}
	defer rows.Close()

	messages := make([]Message, 0, limit)
	for rows.Next() {
		var message Message
		var created any
		if err := rows.Scan(&message.ID, &message.SessionID, &message.Role, &message.Content, &created); err != nil {
			return nil, fmt.Errorf("load messages: %w", err)
		}
		message.CreatedAt = formatTimestamp(created)
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load messages: %w", err)
	}

	for left, right := 0, len(messages)-1; left < right; left, right = left+1, right-1 {
		messages[left], messages[right] = messages[right], messages[left]
	}
	return messages, nil
}

func (s *Store) ClearMessages(ctx context.Context, sessionID string) (int64, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE session_id = ?`, sessionID)
	if err != nil {
		return 0, fmt.Errorf("clear messages: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("clear messages: %w", err)
	}
	if err := s.Touch(ctx, sessionID); err != nil {
		return 0, err
	}
	return count, nil
}

func (s *Store) DeleteSession(ctx context.Context, id string) (int64, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return 0, errors.New("session id is required")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("delete session: %w", err)
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE session_id = ?`, id)
	if err != nil {
		return 0, fmt.Errorf("delete session messages: %w", err)
	}
	removed, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete session messages: %w", err)
	}

	result, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return 0, fmt.Errorf("delete session: %w", err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete session: %w", err)
	}
	if deleted == 0 {
		return 0, fmt.Errorf("session %q not found", id)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("delete session: %w", err)
	}
	return removed, nil
}

func (s *Store) Touch(ctx context.Context, sessionID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET updated_at = ? WHERE id = ?`, timestamp(), sessionID)
	if err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	return nil
}

func (s *Store) UpsertSessionSummary(ctx context.Context, sessionID, source, summary string, messageCount int) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("session id is required")
	}
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return errors.New("session summary is required")
	}
	source = strings.TrimSpace(source)
	if messageCount < 0 {
		messageCount = 0
	}
	now := timestamp()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO session_summaries (session_id, source, summary, message_count, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			source = excluded.source,
			summary = excluded.summary,
			message_count = excluded.message_count,
			updated_at = excluded.updated_at`,
		sessionID, source, summary, messageCount, now,
	); err != nil {
		return fmt.Errorf("upsert session summary: %w", err)
	}
	return nil
}

func (s *Store) SessionSummary(ctx context.Context, sessionID string) (SessionSummary, bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	var item SessionSummary
	var updated any
	err := s.db.QueryRowContext(ctx, `
		SELECT session_id, source, summary, message_count, updated_at
		FROM session_summaries WHERE session_id = ?`, sessionID,
	).Scan(&item.SessionID, &item.Source, &item.Summary, &item.MessageCount, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionSummary{}, false, nil
	}
	if err != nil {
		return SessionSummary{}, false, fmt.Errorf("load session summary: %w", err)
	}
	item.UpdatedAt = formatTimestamp(updated)
	return item, true, nil
}

func (s *Store) RecentOtherSessionSummaries(ctx context.Context, excludeSessionID string, limit, maxChars int) ([]SessionSummary, error) {
	if limit <= 0 || maxChars <= 0 {
		return []SessionSummary{}, nil
	}
	excludeSessionID = strings.TrimSpace(excludeSessionID)
	rows, err := s.db.QueryContext(ctx, `
		SELECT session_id, source, summary, message_count, updated_at
		FROM session_summaries
		WHERE session_id <> ? AND TRIM(summary) <> ''
		ORDER BY updated_at DESC, session_id ASC
		LIMIT ?`, excludeSessionID, limit)
	if err != nil {
		return nil, fmt.Errorf("load session summaries: %w", err)
	}
	defer rows.Close()

	summaries := make([]SessionSummary, 0, limit)
	remaining := maxChars
	for rows.Next() {
		var item SessionSummary
		var updated any
		if err := rows.Scan(&item.SessionID, &item.Source, &item.Summary, &item.MessageCount, &updated); err != nil {
			return nil, fmt.Errorf("scan session summary: %w", err)
		}
		item.UpdatedAt = formatTimestamp(updated)
		item.Summary = strings.TrimSpace(item.Summary)
		if item.Summary == "" {
			continue
		}
		if remaining <= 0 {
			break
		}
		runes := []rune(item.Summary)
		truncated := false
		if len(runes) > remaining {
			item.Summary = strings.TrimSpace(string(runes[:remaining]))
			truncated = true
		}
		if item.Summary == "" {
			if truncated {
				break
			}
			continue
		}
		summaries = append(summaries, item)
		remaining -= len([]rune(item.Summary))
		if truncated || remaining <= 0 {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load session summaries: %w", err)
	}
	return summaries, nil
}

func (s *Store) AddMemoryIfUnique(ctx context.Context, fact, category string) (Memory, bool, error) {
	fact = strings.TrimSpace(fact)
	if fact == "" {
		return Memory{}, false, errors.New("memory fact is required")
	}
	s.dedupeMu.Lock()
	defer s.dedupeMu.Unlock()

	existing, err := s.allMemories(ctx)
	if err != nil {
		return Memory{}, false, err
	}
	for _, item := range existing {
		if strings.EqualFold(strings.TrimSpace(item.Fact), fact) {
			return item, false, nil
		}
	}
	created, err := s.AddMemory(ctx, fact, category)
	if err != nil {
		return Memory{}, false, err
	}
	return created, true, nil
}

func (s *Store) allMemories(ctx context.Context) ([]Memory, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, fact, category, created_at FROM long_term_memories
		ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("load memories: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows)
}

func (s *Store) AddMemory(ctx context.Context, fact, category string) (Memory, error) {
	fact = strings.TrimSpace(fact)
	if fact == "" {
		return Memory{}, errors.New("memory fact is required")
	}
	category = strings.TrimSpace(category)
	if category == "" {
		category = "general"
	}
	now := timestamp()
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO long_term_memories (fact, category, created_at) VALUES (?, ?, ?)`,
		fact, category, now,
	)
	if err != nil {
		return Memory{}, fmt.Errorf("add memory: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Memory{}, fmt.Errorf("add memory: %w", err)
	}
	return Memory{ID: id, Fact: fact, Category: category, CreatedAt: now}, nil
}

func (s *Store) Memories(ctx context.Context, limit int) ([]Memory, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, fact, category, created_at FROM long_term_memories
		ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("load memories: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows)
}

func (s *Store) SearchMemories(ctx context.Context, query string, limit int) ([]Memory, error) {
	if limit <= 0 {
		limit = 10
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return s.Memories(ctx, limit)
	}
	pattern := "%" + query + "%"
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, fact, category, created_at FROM long_term_memories
		WHERE fact LIKE ? OR category LIKE ?
		ORDER BY id DESC LIMIT ?`, pattern, pattern, limit)
	if err != nil {
		return nil, fmt.Errorf("search memories: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows)
}

func (s *Store) latestByCwd(ctx context.Context, cwd, source string) (Session, bool, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.name, s.cwd, s.source, s.created_at, s.updated_at,
		       (SELECT COUNT(*) FROM messages m WHERE m.session_id = s.id)
		FROM sessions s WHERE s.cwd = ? AND s.source = ?
		ORDER BY s.updated_at DESC LIMIT 1`, cwd, source)
	session, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, false, nil
	}
	if err != nil {
		return Session{}, false, err
	}
	return session, true, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanSession(row scanner) (Session, error) {
	var session Session
	var created, updated any
	err := row.Scan(&session.ID, &session.Name, &session.Cwd, &session.Source, &created, &updated, &session.MessageCount)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, sql.ErrNoRows
		}
		return Session{}, fmt.Errorf("scan session: %w", err)
	}
	session.CreatedAt = formatTimestamp(created)
	session.UpdatedAt = formatTimestamp(updated)
	return session, nil
}

func scanMemories(rows *sql.Rows) ([]Memory, error) {
	memories := make([]Memory, 0, 16)
	for rows.Next() {
		var item Memory
		var created any
		if err := rows.Scan(&item.ID, &item.Fact, &item.Category, &created); err != nil {
			return nil, fmt.Errorf("scan memory: %w", err)
		}
		item.CreatedAt = formatTimestamp(created)
		memories = append(memories, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("scan memory: %w", err)
	}
	return memories, nil
}

func defaultSessionName(cwd string) string {
	base := filepath.Base(strings.TrimSpace(cwd))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "default"
	}
	return base
}

func timestamp() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func formatTimestamp(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case time.Time:
		return typed.UTC().Format(time.RFC3339)
	case string:
		return typed
	case []byte:
		return string(typed)
	default:
		return fmt.Sprint(typed)
	}
}

func isHex(value string) bool {
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

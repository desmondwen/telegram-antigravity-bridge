package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type TopicStore struct {
	db *sql.DB
}

type Binding struct {
	ID          int64
	ChatID      int64
	TopicID     int
	ThreadID    string
	ProjectID   string
	Workspace   string
	TopicTitle  string
	Provider    string
	Model       string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	ArchivedAt  *time.Time
}

func New(path string) (*TopicStore, error) {
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	if err := migrate(db); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}

	return &TopicStore{db: db}, nil
}

func migrate(db *sql.DB) error {
	schema := `
	CREATE TABLE IF NOT EXISTS bindings (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		chat_id INTEGER NOT NULL,
		topic_id INTEGER NOT NULL DEFAULT 0,
		thread_id TEXT NOT NULL,
		project_id TEXT,
		workspace TEXT,
		topic_title TEXT,
		provider TEXT,
		model TEXT,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		archived_at DATETIME,
		UNIQUE(chat_id, topic_id)
	);
	CREATE INDEX IF NOT EXISTS idx_bindings_chat ON bindings(chat_id);
	CREATE INDEX IF NOT EXISTS idx_bindings_thread ON bindings(thread_id);
	`
	_, err := db.Exec(schema)
	return err
}

func (s *TopicStore) Close() error {
	return s.db.Close()
}

func (s *TopicStore) GetBinding(ctx context.Context, chatID int64, topicID int) (*Binding, error) {
	var b Binding
	err := s.db.QueryRowContext(ctx, `
		SELECT id, chat_id, topic_id, thread_id, project_id, workspace, topic_title, provider, model, created_at, updated_at, archived_at
		FROM bindings WHERE chat_id = ? AND topic_id = ? AND archived_at IS NULL
	`, chatID, topicID).Scan(
		&b.ID, &b.ChatID, &b.TopicID, &b.ThreadID, &b.ProjectID, &b.Workspace,
		&b.TopicTitle, &b.Provider, &b.Model, &b.CreatedAt, &b.UpdatedAt, &b.ArchivedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (s *TopicStore) CreateBinding(ctx context.Context, b *Binding) error {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO bindings (chat_id, topic_id, thread_id, project_id, workspace, topic_title, provider, model)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(chat_id, topic_id) DO UPDATE SET
			thread_id = excluded.thread_id,
			project_id = excluded.project_id,
			workspace = excluded.workspace,
			topic_title = excluded.topic_title,
			provider = excluded.provider,
			model = excluded.model,
			updated_at = CURRENT_TIMESTAMP,
			archived_at = NULL
	`, b.ChatID, b.TopicID, b.ThreadID, b.ProjectID, b.Workspace, b.TopicTitle, b.Provider, b.Model)
	if err != nil {
		return err
	}
	b.ID, _ = res.LastInsertId()
	return nil
}

func (s *TopicStore) ArchiveBinding(ctx context.Context, chatID int64, topicID int) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE bindings SET archived_at = CURRENT_TIMESTAMP
		WHERE chat_id = ? AND topic_id = ? AND archived_at IS NULL
	`, chatID, topicID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *TopicStore) ListBindingsByChat(ctx context.Context, chatID int64) ([]*Binding, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, chat_id, topic_id, thread_id, project_id, workspace, topic_title, provider, model, created_at, updated_at, archived_at
		FROM bindings WHERE chat_id = ? ORDER BY updated_at DESC
	`, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []*Binding
	for rows.Next() {
		var b Binding
		if err := rows.Scan(
			&b.ID, &b.ChatID, &b.TopicID, &b.ThreadID, &b.ProjectID, &b.Workspace,
			&b.TopicTitle, &b.Provider, &b.Model, &b.CreatedAt, &b.UpdatedAt, &b.ArchivedAt,
		); err != nil {
			return nil, err
		}
		result = append(result, &b)
	}
	return result, rows.Err()
}

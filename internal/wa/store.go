package wa

import (
	"database/sql"
	"fmt"
	"os"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// ChatSummary represents a conversation item in the sidebar.
type ChatSummary struct {
	JID           string
	Name          string
	LastMessage   string
	LastTimestamp int64
	Unread        int
}

// ChatMessage represents a single message in a conversation.
type ChatMessage struct {
	ID         string
	ChatJID    string
	SenderJID  string
	SenderName string
	Body       string
	Timestamp  int64
	FromMe     bool
}

// LocalStore persists chats and messages in a local SQLite database.
type LocalStore struct {
	db *sql.DB
}

// NewLocalStore opens (or creates) the local chat SQLite database.
func NewLocalStore(dbPath string) (*LocalStore, error) {
	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?_journal_mode=WAL&_busy_timeout=5000", dbPath))
	if err != nil {
		return nil, err
	}

	schema := `
	CREATE TABLE IF NOT EXISTS chats (
		jid TEXT PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		last_message TEXT NOT NULL DEFAULT '',
		last_timestamp INTEGER NOT NULL DEFAULT 0,
		unread INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE IF NOT EXISTS messages (
		id TEXT PRIMARY KEY,
		chat_jid TEXT NOT NULL,
		sender_jid TEXT NOT NULL DEFAULT '',
		sender_name TEXT NOT NULL DEFAULT '',
		body TEXT NOT NULL DEFAULT '',
		timestamp INTEGER NOT NULL DEFAULT 0,
		from_me INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX IF NOT EXISTS idx_messages_chat_ts ON messages(chat_jid, timestamp);
	`
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	_ = os.Chmod(dbPath, 0o600)

	return &LocalStore{db: db}, nil
}

// Close closes the underlying SQLite database.
func (s *LocalStore) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// UpsertChat creates or updates a chat summary.
func (s *LocalStore) UpsertChat(jid, name, lastMsg string, ts int64, incrementUnread bool) error {
	unreadInc := 0
	if incrementUnread {
		unreadInc = 1
	}
	_, err := s.db.Exec(`
		INSERT INTO chats (jid, name, last_message, last_timestamp, unread)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(jid) DO UPDATE SET
			name = CASE WHEN excluded.name != '' AND excluded.name != excluded.jid THEN excluded.name ELSE chats.name END,
			last_message = CASE WHEN excluded.last_timestamp >= chats.last_timestamp AND excluded.last_message != '' THEN excluded.last_message ELSE chats.last_message END,
			last_timestamp = MAX(chats.last_timestamp, excluded.last_timestamp),
			unread = chats.unread + ?
	`, jid, name, lastMsg, ts, unreadInc, unreadInc)
	return err
}

// SaveMessage stores a message and updates its parent chat.
// It returns true if the message was newly inserted (not a duplicate).
func (s *LocalStore) SaveMessage(msg ChatMessage, chatName string, incrementUnread bool) (bool, error) {
	if msg.Timestamp == 0 {
		msg.Timestamp = time.Now().Unix()
	}
	fromMe := 0
	if msg.FromMe {
		fromMe = 1
	}
	res, err := s.db.Exec(`
		INSERT OR IGNORE INTO messages (id, chat_jid, sender_jid, sender_name, body, timestamp, from_me)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, msg.ID, msg.ChatJID, msg.SenderJID, msg.SenderName, msg.Body, msg.Timestamp, fromMe)
	if err != nil {
		return false, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return false, nil
	}

	if chatName == "" {
		chatName = msg.ChatJID
	}
	return true, s.UpsertChat(msg.ChatJID, chatName, msg.Body, msg.Timestamp, incrementUnread)
}

// ClearUnread resets the unread counter for a chat.
func (s *LocalStore) ClearUnread(chatJID string) error {
	_, err := s.db.Exec(`UPDATE chats SET unread = 0 WHERE jid = ?`, chatJID)
	return err
}

// ListChats returns all chats ordered by most recent activity.
func (s *LocalStore) ListChats(filter string) ([]ChatSummary, error) {
	var rows *sql.Rows
	var err error
	if filter != "" {
		like := "%" + filter + "%"
		rows, err = s.db.Query(`
			SELECT jid, name, last_message, last_timestamp, unread
			FROM chats
			WHERE name LIKE ? OR jid LIKE ? OR last_message LIKE ?
			ORDER BY last_timestamp DESC
		`, like, like, like)
	} else {
		rows, err = s.db.Query(`
			SELECT jid, name, last_message, last_timestamp, unread
			FROM chats
			ORDER BY last_timestamp DESC
		`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var chats []ChatSummary
	for rows.Next() {
		var c ChatSummary
		if err := rows.Scan(&c.JID, &c.Name, &c.LastMessage, &c.LastTimestamp, &c.Unread); err != nil {
			return nil, err
		}
		chats = append(chats, c)
	}
	return chats, rows.Err()
}

// GetMessages returns recent messages for a chat ordered oldest-to-newest.
func (s *LocalStore) GetMessages(chatJID string, limit int) ([]ChatMessage, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(`
		SELECT id, chat_jid, sender_jid, sender_name, body, timestamp, from_me
		FROM (
			SELECT id, chat_jid, sender_jid, sender_name, body, timestamp, from_me
			FROM messages
			WHERE chat_jid = ?
			ORDER BY timestamp DESC
			LIMIT ?
		)
		ORDER BY timestamp ASC
	`, chatJID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var msgs []ChatMessage
	for rows.Next() {
		var m ChatMessage
		var fromMe int
		if err := rows.Scan(&m.ID, &m.ChatJID, &m.SenderJID, &m.SenderName, &m.Body, &m.Timestamp, &fromMe); err != nil {
			return nil, err
		}
		m.FromMe = fromMe != 0
		msgs = append(msgs, m)
	}
	return msgs, rows.Err()
}

// WipeAll clears all local chats and messages (used on logout).
func (s *LocalStore) WipeAll() error {
	_, err := s.db.Exec(`DELETE FROM messages; DELETE FROM chats;`)
	return err
}

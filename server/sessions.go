package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
)

// startSession returns a new secret. Only its hash is stored.
func (l *Library) startSession(userID int64, label string, isKey bool) (string, error) {
	secret := rand.Text()
	return secret, l.saveSession(secret, userID, label, isKey)
}

// startPhone gives an app a key for uploading and a session for browsing.
// Removing the key ends the session too.
func (l *Library) startPhone(userID int64, device string) (key, session string, err error) {
	key, err = l.startSession(userID, device, true)
	if err != nil {
		return "", "", err
	}
	session, err = l.startSession(userID, device, false)
	if err != nil {
		return "", "", err
	}
	_, err = l.db.Exec(`UPDATE sessions SET key_id = (SELECT id FROM sessions WHERE hash = ?) WHERE hash = ?`,
		hashSecret(key), hashSecret(session))
	return key, session, err
}

// sessionOfPhone finds where an app browses, by the key it uploads with.
func (l *Library) sessionOfPhone(key string) (session string, err error) {
	err = l.db.QueryRow(`SELECT hash FROM sessions WHERE key_id = (SELECT id FROM sessions WHERE hash = ? AND is_key)`, key).Scan(&session)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return session, err
}

func (l *Library) endPhone(key string) error {
	_, err := l.db.Exec(`DELETE FROM sessions WHERE hash = ? AND is_key`, hashSecret(key))
	return err
}

func (l *Library) saveSession(secret string, userID int64, label string, isKey bool) error {
	_, err := l.db.Exec(`DELETE FROM sessions WHERE NOT is_key
		AND COALESCE(used_at, created_at) < datetime('now', '-1 year')`)
	if err != nil {
		return err
	}
	_, err = l.db.Exec(`INSERT INTO sessions (hash, user_id, label, is_key) VALUES (?, ?, ?, ?)`,
		hashSecret(secret), userID, label, isKey)
	return err
}

func (l *Library) accountFor(secret string) (Account, error) {
	hash := hashSecret(secret)
	account := Account{Library: l, session: hash}
	user := &account.User
	err := l.db.QueryRow(`SELECT users.id, name, is_admin, folder, is_key FROM users
		JOIN sessions ON user_id = users.id WHERE hash = ?`, hash).
		Scan(&user.ID, &user.Name, &user.IsAdmin, &user.Folder, &account.ViaKey)
	if errors.Is(err, sql.ErrNoRows) {
		return account, ErrNotFound
	}
	if err != nil {
		return account, err
	}
	_, err = l.db.Exec(`UPDATE sessions SET used_at = datetime('now')
		WHERE hash = ? AND COALESCE(used_at, '') < datetime('now', '-1 hour')`, hash)
	return account, err
}

func (l *Library) endSession(secret string) error {
	_, err := l.db.Exec(`DELETE FROM sessions WHERE hash = ? AND NOT is_key`, hashSecret(secret))
	return err
}

func hashSecret(secret string) string {
	hash := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(hash[:])
}

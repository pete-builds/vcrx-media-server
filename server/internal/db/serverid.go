package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// serverIDKey is the settings row that holds the server's identity.
const serverIDKey = "server_id"

// ServerID is this server's stable identity: 32 random hex digits, made the
// first time it is asked for and kept in the settings table from then on.
// GET /api/v1/server and the mDNS advert (TXT id) carry it, so an app can
// tell two servers with the same name apart, and the same server found on
// two networks for one. It is random, not derived from anything about the
// host, and says nothing about the owner.
func ServerID(ctx context.Context, conn *sql.DB) (string, error) {
	var id string
	err := conn.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, serverIDKey).Scan(&id)
	if err == nil && validServerID(id) {
		return id, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	// A row that is there but unusable (hand-edited: any value that is not
	// 32 lowercase hex digits, the same test as validServerID) is replaced;
	// otherwise another process may have won the insert, so read back
	// whichever stuck.
	if _, err := conn.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
		WHERE length(settings.value) != 32 OR settings.value GLOB '*[^0-9a-f]*'`,
		serverIDKey, hex.EncodeToString(b[:]), time.Now().UnixMilli()); err != nil {
		return "", err
	}
	if err := conn.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, serverIDKey).Scan(&id); err != nil {
		return "", err
	}
	if !validServerID(id) {
		return "", errors.New("settings.server_id is not 32 hex digits; delete that row to make a new one")
	}
	return id, nil
}

func validServerID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

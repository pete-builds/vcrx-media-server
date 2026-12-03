package dlna

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Settings are what an admin sets in Settings, DLNA. Port 0 is the default
// from vcrx.yaml.
type Settings struct {
	Enabled    bool    `json:"enabled"`
	Port       int     `json:"port"`
	LibraryIDs []int64 `json:"library_ids"`
}

// load reads the saved settings and the device UUID, creating the row (off,
// with a new UUID) the first time.
func load(ctx context.Context, db *sql.DB) (Settings, string, error) {
	var st Settings
	var port sql.NullInt64
	var id string
	err := db.QueryRowContext(ctx, `SELECT enabled, port, device_uuid FROM dlna_settings WHERE id = 1`).Scan(&st.Enabled, &port, &id)
	if errors.Is(err, sql.ErrNoRows) {
		id, err = newUUID()
		if err != nil {
			return st, "", err
		}
		if _, err = db.ExecContext(ctx, `INSERT INTO dlna_settings (id, enabled, port, device_uuid, updated_at) VALUES (1, 0, NULL, ?, ?)
			ON CONFLICT (id) DO NOTHING`, id, time.Now().UnixMilli()); err != nil {
			return st, "", err
		}
		// Another process may have won the insert; read back whichever stuck.
		err = db.QueryRowContext(ctx, `SELECT enabled, port, device_uuid FROM dlna_settings WHERE id = 1`).Scan(&st.Enabled, &port, &id)
	}
	if err != nil {
		return st, "", err
	}
	st.Port = int(port.Int64)
	rows, err := db.QueryContext(ctx, `SELECT d.library_id FROM dlna_libraries d JOIN libraries l ON l.id = d.library_id ORDER BY l.name`)
	if err != nil {
		return st, "", err
	}
	defer func() { _ = rows.Close() }()
	st.LibraryIDs = []int64{}
	for rows.Next() {
		var lid int64
		if err := rows.Scan(&lid); err != nil {
			return st, "", err
		}
		st.LibraryIDs = append(st.LibraryIDs, lid)
	}
	return st, id, rows.Err()
}

// save stores new settings in one transaction. The library ids have already
// been checked to exist.
func save(ctx context.Context, db *sql.DB, st Settings) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UnixMilli()
	var port any
	if st.Port != 0 {
		port = st.Port
	}
	if _, err := tx.ExecContext(ctx, `UPDATE dlna_settings SET enabled = ?, port = ?, updated_at = ? WHERE id = 1`, st.Enabled, port, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM dlna_libraries`); err != nil {
		return err
	}
	for _, id := range st.LibraryIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO dlna_libraries (library_id, shared_at) VALUES (?, ?) ON CONFLICT DO NOTHING`, id, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Library is one library as Settings lists it, ticked or not.
type Library struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Shared bool   `json:"shared"`
}

func libraries(ctx context.Context, db *sql.DB) ([]Library, error) {
	rows, err := db.QueryContext(ctx, `SELECT l.id, l.name, l.kind, d.library_id IS NOT NULL FROM libraries l
		LEFT JOIN dlna_libraries d ON d.library_id = l.id ORDER BY l.name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Library{}
	for rows.Next() {
		var l Library
		if err := rows.Scan(&l.ID, &l.Name, &l.Kind, &l.Shared); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// newUUID is a random (version 4) UUID.
func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

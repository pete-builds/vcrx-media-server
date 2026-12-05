package db

import (
	"context"
	"path/filepath"
	"testing"
)

// The server id is made once, kept, and replaced only when the stored one is
// not a usable id.
func TestServerIDIsStable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	conn, err := Open(filepath.Join(t.TempDir(), "vcrx.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := Migrate(ctx, conn, "", quiet()); err != nil {
		t.Fatal(err)
	}
	a, err := ServerID(ctx, conn)
	if err != nil || !validServerID(a) {
		t.Fatalf("first: %q, %v", a, err)
	}
	b, err := ServerID(ctx, conn)
	if err != nil || b != a {
		t.Fatalf("second: %q, %v; want %q again", b, err, a)
	}
	if _, err := conn.Exec(`UPDATE settings SET value = 'not an id' WHERE key = 'server_id'`); err != nil {
		t.Fatal(err)
	}
	c, err := ServerID(ctx, conn)
	if err != nil || !validServerID(c) || c == a {
		t.Fatalf("after a broken row: %q, %v", c, err)
	}
	// Right length, wrong digits: replaced too, not refused.
	if _, err := conn.Exec(`UPDATE settings SET value = 'ABCDEF0123456789ABCDEF0123456789' WHERE key = 'server_id'`); err != nil {
		t.Fatal(err)
	}
	d, err := ServerID(ctx, conn)
	if err != nil || !validServerID(d) || d == c {
		t.Fatalf("after a 32 character row that is not lowercase hex: %q, %v", d, err)
	}
	for _, bad := range []string{"", "ABCDEF0123456789abcdef0123456789", "abcdef0123456789abcdef012345678", "g" + c[1:]} {
		if validServerID(bad) {
			t.Errorf("validServerID(%q) = true", bad)
		}
	}
}

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pete-builds/vcrx-media-server/server/internal/mdns"
)

// Settings, Discovery: admins only; enabled is required; a switch that
// cannot be applied is 409, not saved, and its error shows on the next read.
func TestAdminMDNSSettings(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// An interface this machine does not have, so turning it on fails the
	// same way everywhere, without touching the network.
	f.srv.MDNS = mdns.New(mdns.Options{DB: f.db, Log: f.srv.Log, ServerName: "Test", ServerID: "0123456789abcdef0123456789abcdef",
		Version: "test", Port: 3750, Default: false, Interfaces: []string{"vcrx-test-none0"}})
	if r := f.do("GET", "/api/v1/admin/mdns", f.friendTok, nil); r.code != http.StatusForbidden {
		t.Fatalf("friend reads the setting: %d", r.code)
	}
	if r := f.do("PUT", "/api/v1/admin/mdns", f.friendTok, map[string]any{"enabled": false}); r.code != http.StatusForbidden {
		t.Fatalf("friend changes the setting: %d", r.code)
	}
	var st mdns.Status
	r := f.do("GET", "/api/v1/admin/mdns", f.adminTok, nil)
	r.json(t, &st)
	if r.code != 200 || st.Enabled || st.Running || st.Chosen || st.Default || st.ServiceType != "_vcrx._tcp" || st.Instance != "Test (012345)" ||
		st.Port != 3750 || st.MDNSPort != 5353 || st.Interfaces == nil || !strings.Contains(st.InterfacesError, "vcrx-test-none0") {
		t.Fatalf("default: %d %s", r.code, r.body)
	}
	for _, body := range []map[string]any{{}, {"enabled": nil}, {"enabled": "yes"}, {"enabled": true, "surprise": 1}} {
		if r := f.do("PUT", "/api/v1/admin/mdns", f.adminTok, body); r.code != http.StatusBadRequest {
			t.Errorf("PUT %v: %d %s, want 400", body, r.code, r.body)
		}
	}
	r = f.do("PUT", "/api/v1/admin/mdns", f.adminTok, map[string]any{"enabled": true})
	if r.code != http.StatusConflict || !strings.Contains(string(r.body), "mdns_unavailable") || !strings.Contains(string(r.body), "vcrx-test-none0") {
		t.Fatalf("turn on without a home interface: %d %s, want 409", r.code, r.body)
	}
	st = mdns.Status{}
	f.do("GET", "/api/v1/admin/mdns", f.adminTok, nil).json(t, &st)
	if st.Enabled || st.Running || st.Chosen || !strings.Contains(st.Error, "vcrx-test-none0") {
		t.Fatalf("after a refused switch: %+v", st)
	}
	r = f.do("PUT", "/api/v1/admin/mdns", f.adminTok, map[string]any{"enabled": false})
	st = mdns.Status{}
	r.json(t, &st)
	if r.code != 200 || st.Enabled || !st.Chosen || st.Error != "" {
		t.Fatalf("turn off: %d %s", r.code, r.body)
	}
}

// GET /api/v1/server carries the server id when there is one.
func TestServerInfoCarriesServerID(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if r := f.do("GET", "/api/v1/server", "", nil); strings.Contains(string(r.body), "server_id") {
		t.Fatalf("no id set, yet: %s", r.body)
	}
	f.srv.ServerID = "0123456789abcdef0123456789abcdef"
	if r := f.do("GET", "/api/v1/server", "", nil); !strings.Contains(string(r.body), `"server_id":"0123456789abcdef0123456789abcdef"`) {
		t.Fatalf("with an id: %s", r.body)
	}
}

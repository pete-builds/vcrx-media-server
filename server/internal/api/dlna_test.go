package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pete-builds/vcrx-media-server/server/internal/dlna"
)

// Settings, DLNA: admins only; bad values are 400, settings that cannot be
// applied are 409 and not saved, and the error shows on the next read.
func TestAdminDLNASettings(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// An interface this machine does not have, so turning DLNA on fails the
	// same way everywhere, without touching the network.
	f.srv.DLNA = dlna.New(dlna.Options{DB: f.db, Log: f.srv.Log, ServerName: "Test", Version: "test", DefaultPort: 3751, MainPort: 3750,
		Interfaces: []string{"vcrx-test-none0"}})
	if r := f.do("GET", "/api/v1/admin/dlna", f.friendTok, nil); r.code != http.StatusForbidden {
		t.Fatalf("friend reads DLNA settings: %d", r.code)
	}
	if r := f.do("PUT", "/api/v1/admin/dlna", f.friendTok, map[string]any{"enabled": true}); r.code != http.StatusForbidden {
		t.Fatalf("friend changes DLNA settings: %d", r.code)
	}
	var st dlna.Status
	r := f.do("GET", "/api/v1/admin/dlna", f.adminTok, nil)
	r.json(t, &st)
	if r.code != 200 || st.Enabled || st.Running || st.Port != 3751 || st.DefaultPort != 3751 || st.MainPort != 3750 || st.SSDPPort != 1900 ||
		len(st.Libraries) != 2 || st.Libraries[0].Shared || st.Addresses == nil {
		t.Fatalf("default: %d %s", r.code, r.body)
	}
	movies := st.Libraries[0].ID
	for _, body := range []map[string]any{
		{"enabled": true, "port": 80, "library_ids": []int64{movies}},
		{"enabled": true, "port": 65536},
		{"enabled": true, "port": 3750},
		{"enabled": true, "port": 4000, "library_ids": []int64{424242}},
		{"enabled": true, "port": 4000, "surprise": 1},
		// library_ids must be given: leaving it out never unticks everything.
		{"enabled": false, "port": 4000},
		{"enabled": false, "port": 4000, "library_ids": nil},
		{"port": 4000, "library_ids": []int64{movies}},
		// So must the port (0 follows the default), so no save drops an override.
		{"enabled": false, "library_ids": []int64{movies}},
		{"enabled": false, "port": nil, "library_ids": []int64{movies}},
	} {
		if r := f.do("PUT", "/api/v1/admin/dlna", f.adminTok, body); r.code != http.StatusBadRequest {
			t.Errorf("PUT %v: %d %s, want 400", body, r.code, r.body)
		}
	}
	r = f.do("PUT", "/api/v1/admin/dlna", f.adminTok, map[string]any{"enabled": true, "port": 4000, "library_ids": []int64{movies}})
	if r.code != http.StatusConflict || !strings.Contains(string(r.body), "dlna_unavailable") || !strings.Contains(string(r.body), "vcrx-test-none0") {
		t.Fatalf("enable without a home interface: %d %s, want 409", r.code, r.body)
	}
	f.do("GET", "/api/v1/admin/dlna", f.adminTok, nil).json(t, &st)
	if st.Enabled || st.Running || st.Port != 3751 || st.Libraries[0].Shared || !strings.Contains(st.Error, "vcrx-test-none0") {
		t.Fatalf("after a refused enable: %+v", st)
	}
	// Off with a library ticked and a port picked: saved, nothing to bind.
	r = f.do("PUT", "/api/v1/admin/dlna", f.adminTok, map[string]any{"enabled": false, "port": 4000, "library_ids": []int64{movies}})
	st = dlna.Status{}
	r.json(t, &st)
	if r.code != 200 || st.Enabled || st.Port != 4000 || !st.Libraries[0].Shared || st.Libraries[1].Shared || st.Error != "" {
		t.Fatalf("save while off: %d %s", r.code, r.body)
	}
	if st.ConfiguredPort != 4000 || len(st.Interfaces) != 0 || !strings.Contains(st.InterfacesError, "vcrx-test-none0") {
		t.Fatalf("configured port and interfaces: %s", r.body)
	}
	// An explicit [] is fine: it unticks everything. Port 0 follows the default.
	r = f.do("PUT", "/api/v1/admin/dlna", f.adminTok, map[string]any{"enabled": false, "port": 0, "library_ids": []int64{}})
	st = dlna.Status{}
	r.json(t, &st)
	if r.code != 200 || st.Libraries[0].Shared || st.ConfiguredPort != 0 || st.Port != 3751 {
		t.Fatalf("explicit []: %d %s", r.code, r.body)
	}
}

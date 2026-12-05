package api

import (
	"errors"
	"net/http"

	"github.com/pete-builds/vcrx-media-server/server/internal/mdns"
)

// adminMDNS reports whether the apps can find the server on the home network
// (mDNS), and where it is advertised.
func (s *Server) adminMDNS(w http.ResponseWriter, r *http.Request) {
	if s.MDNS == nil {
		writeError(w, http.StatusNotFound, "not_found", "Finding the server on the network is not available on this server.")
		return
	}
	st, err := s.MDNS.Status(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// adminSetMDNS turns the advert on or off at once and keeps the choice. 409
// when it cannot be turned on (UDP 5353 held, no home interface): then
// nothing is saved and it stays off.
func (s *Server) adminSetMDNS(w http.ResponseWriter, r *http.Request) {
	if s.MDNS == nil {
		writeError(w, http.StatusNotFound, "not_found", "Finding the server on the network is not available on this server.")
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "enabled is required.")
		return
	}
	err := s.MDNS.Save(r.Context(), *in.Enabled)
	var unavailable *mdns.UnavailableError
	switch {
	case errors.As(err, &unavailable):
		writeError(w, http.StatusConflict, "mdns_unavailable", unavailable.Msg)
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	s.adminMDNS(w, r)
}

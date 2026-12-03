package api

import (
	"errors"
	"net/http"

	"github.com/pete-builds/vcrx-media-server/server/internal/dlna"
)

// adminDLNA reports the DLNA settings and whether DLNA is running, where.
func (s *Server) adminDLNA(w http.ResponseWriter, r *http.Request) {
	if s.DLNA == nil {
		writeError(w, http.StatusNotFound, "not_found", "DLNA is not available on this server.")
		return
	}
	st, err := s.DLNA.Status(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// adminSetDLNA turns DLNA on or off, picks its libraries and its port, and
// applies them at once. 409 when they cannot be applied (the port is taken):
// then nothing is saved and what ran before keeps running.
func (s *Server) adminSetDLNA(w http.ResponseWriter, r *http.Request) {
	if s.DLNA == nil {
		writeError(w, http.StatusNotFound, "not_found", "DLNA is not available on this server.")
		return
	}
	var in dlna.Settings
	if !readJSON(w, r, &in) {
		return
	}
	if in.LibraryIDs == nil {
		in.LibraryIDs = []int64{}
	}
	err := s.DLNA.Save(r.Context(), in)
	var bad *dlna.BadRequestError
	var unavailable *dlna.UnavailableError
	switch {
	case errors.As(err, &bad):
		writeError(w, http.StatusBadRequest, "bad_request", bad.Msg)
		return
	case errors.As(err, &unavailable):
		writeError(w, http.StatusConflict, "dlna_unavailable", unavailable.Msg)
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	s.adminDLNA(w, r)
}

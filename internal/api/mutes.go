package api

import (
	"context"
	"net/http"
	"time"
)

// muteDurations are how long a device can be muted for ("forever": until
// it is unmuted).
var muteDurations = map[string]time.Duration{
	"1h": time.Hour, "8h": 8 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "forever": 0,
}

// mutes lists the devices whose alerts are muted now.
func (s *Server) mutes(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListMutes(r.Context(), time.Now())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// muteNode mutes every alert of a node for a while ({duration}: 1h, 8h,
// 24h, 7d or forever). From the next round (asked for now) its alerts are
// not raised nor notified, and its open ones resolve silently.
func (s *Server) muteNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Duration string `json:"duration"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	d, ok := muteDurations[body.Duration]
	if !ok {
		writeError(w, http.StatusBadRequest, "duration must be 1h, 8h, 24h, 7d or forever")
		return
	}
	known, err := s.knownNode(r.Context(), id)
	if err != nil {
		internalError(w, err)
		return
	}
	if !known {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	now := time.Now()
	var until *time.Time
	if d > 0 {
		t := now.Add(d)
		until = &t
	}
	m, err := s.Store.MuteNode(r.Context(), id, until, now)
	if err != nil {
		internalError(w, err)
		return
	}
	s.Collector.Refresh()
	writeJSON(w, http.StatusOK, m)
}

// unmuteNode ends a node's mute: its alerts are raised again from the next
// round (asked for now), as new ones.
func (s *Server) unmuteNode(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.UnmuteNode(r.Context(), r.PathValue("id")); err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusNotFound, "node not muted")
			return
		}
		internalError(w, err)
		return
	}
	s.Collector.Refresh()
	w.WriteHeader(http.StatusNoContent)
}

// knownNode reports whether a node is on the map or in the device list.
func (s *Server) knownNode(ctx context.Context, id string) (bool, error) {
	if id == "" {
		return false, nil
	}
	for _, n := range s.Collector.State().Topology.Nodes {
		if n.ID == id {
			return true, nil
		}
	}
	inv, err := s.Store.ListInventory(ctx)
	if err != nil {
		return false, err
	}
	for _, e := range inv {
		if e.ID == id {
			return true, nil
		}
	}
	return false, nil
}

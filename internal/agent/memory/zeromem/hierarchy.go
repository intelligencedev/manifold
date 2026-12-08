package zeromem

// Turn is one atomic trace unit. All derived structure inherits provenance
// from these raw turns; nothing is generated or rewritten.
type Turn struct {
	ProjectID   string
	ID          string
	SessionID   string
	SessionTurn int64
	Speaker     string
	Text        string
	TS          int64
}

// Window is a short-range group of consecutive turns with a running centroid.
type Window struct {
	Episode  uint32
	Start    uint32
	End      uint32
	Centroid []float32
	n        int
}

// Episode groups adjacent windows into a coherent event region.
type Episode struct {
	SessionID string
	Start     uint32
	End       uint32
}

// Hierarchy is the temporal hierarchy of paper eq 5: turns -> windows ->
// episodes. Episodes split on session change, time gap, or centroid
// similarity drop.
type Hierarchy struct {
	Windows     []Window
	Episodes    []Episode
	TurnWindow  []uint32
	TurnEpisode []uint32
	lastTS      int64
	lastSession string
	haveSession bool
}

// PushTurn appends a turn to the hierarchy, rolling windows and episodes as
// boundaries are crossed.
func (h *Hierarchy) PushTurn(turn uint32, sessionID string, ts int64, emb []float32, cfg *Config) {
	sessionChanged := !h.haveSession || h.lastSession != sessionID
	gap := !sessionChanged && ts-h.lastTS > cfg.EpisodeGapSecs

	windowFull := true
	if len(h.Windows) > 0 {
		w := &h.Windows[len(h.Windows)-1]
		windowFull = int(w.End-w.Start+1) >= cfg.WindowSize
	}

	if sessionChanged || gap || windowFull {
		newEpisode := sessionChanged || gap || len(h.Episodes) == 0
		if !newEpisode {
			// Compare the finished window against its episode's previous window.
			last := &h.Windows[len(h.Windows)-1]
			if len(h.Windows) >= 2 {
				prev := &h.Windows[len(h.Windows)-2]
				if prev.Episode == last.Episode {
					a := append([]float32(nil), last.Centroid...)
					b := append([]float32(nil), prev.Centroid...)
					l2Normalize(a)
					l2Normalize(b)
					newEpisode = cosine(a, b) < cfg.EpisodeSimThreshold
				}
			}
		}
		if newEpisode {
			h.Episodes = append(h.Episodes, Episode{SessionID: sessionID, Start: turn, End: turn})
		}
		episode := uint32(len(h.Episodes) - 1)
		h.Windows = append(h.Windows, Window{
			Episode:  episode,
			Start:    turn,
			End:      turn,
			Centroid: append([]float32(nil), emb...),
			n:        1,
		})
	} else {
		w := &h.Windows[len(h.Windows)-1]
		w.End = turn
		for i := range w.Centroid {
			if i < len(emb) {
				w.Centroid[i] = (w.Centroid[i]*float32(w.n) + emb[i]) / float32(w.n+1)
			}
		}
		w.n++
	}

	wid := uint32(len(h.Windows) - 1)
	eid := h.Windows[wid].Episode
	h.Episodes[eid].End = turn
	h.TurnWindow = append(h.TurnWindow, wid)
	h.TurnEpisode = append(h.TurnEpisode, eid)
	h.lastTS = ts
	h.lastSession = sessionID
	h.haveSession = true
}

// WindowsOfEpisode yields (windowID, window) pairs belonging to an episode.
func (h *Hierarchy) WindowsOfEpisode(episode uint32) []struct {
	ID     uint32
	Window *Window
} {
	var out []struct {
		ID     uint32
		Window *Window
	}
	for i := range h.Windows {
		if h.Windows[i].Episode == episode {
			out = append(out, struct {
				ID     uint32
				Window *Window
			}{uint32(i), &h.Windows[i]})
		}
	}
	return out
}

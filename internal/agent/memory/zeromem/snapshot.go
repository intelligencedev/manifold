package zeromem

import (
	"fmt"
	"slices"
	"strings"
)

// Snapshot is the durable representation of an index's derived state. The
// source text remains the durable source's authority; this snapshot only
// avoids repeating embedding work after a process restart.
type Snapshot struct {
	Version  int              `json:"version"`
	Embedder string           `json:"embedder"`
	Revision uint64           `json:"revision"`
	Turns    []SnapshotTurn   `json:"turns"`
	Entities []SnapshotEntity `json:"entities"`
	// SourceVersions lets a synchronizer avoid re-embedding durable sources
	// whose records have not changed since this snapshot was written.
	SourceVersions map[string]string `json:"source_versions,omitempty"`
}

// SnapshotTurn contains one original turn and its normalized dense vector.
type SnapshotTurn struct {
	Turn   Turn      `json:"turn"`
	Vector []float32 `json:"vector"`
}

// SnapshotEntity contains the normalized vector for one observed entity.
type SnapshotEntity struct {
	Canon  string    `json:"canon"`
	Vector []float32 `json:"vector"`
}

const snapshotVersion = 1

// Snapshot returns a deep copy suitable for durable storage.
func (ix *Index) Snapshot() Snapshot {
	ix.mu.RLock()
	defer ix.mu.RUnlock()

	snapshot := Snapshot{
		Version:  snapshotVersion,
		Embedder: ix.embedder.ID(),
		Revision: ix.revision,
		Turns:    make([]SnapshotTurn, len(ix.turns)),
		Entities: make([]SnapshotEntity, len(ix.graph.Entities)),
	}
	for i, turn := range ix.turns {
		var vector []float32
		if i < len(ix.turnVecs) {
			vector = cloneVector(ix.turnVecs[i])
		}
		snapshot.Turns[i] = SnapshotTurn{
			Turn:   turn,
			Vector: vector,
		}
	}
	for i, entity := range ix.graph.Entities {
		var vector []float32
		if i < len(ix.entityVecs) {
			vector = cloneVector(ix.entityVecs[i])
		}
		snapshot.Entities[i] = SnapshotEntity{Canon: entity.Canon, Vector: vector}
	}
	return snapshot
}

// HasSpeaker reports whether the index contains at least one turn from the
// named source. It lets source synchronizers distinguish an empty source from
// a snapshot that still contains records which have since been deleted.
func (ix *Index) HasSpeaker(speaker string) bool {
	speaker = strings.TrimSpace(speaker)
	if speaker == "" {
		return false
	}
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	for _, turn := range ix.turns {
		if strings.EqualFold(strings.TrimSpace(turn.Speaker), speaker) {
			return true
		}
	}
	return false
}

// Restore replaces the derived index with a previously saved snapshot. It
// never invokes the embedding service. The configured selector and verifier
// are intentionally preserved across the restore.
func (ix *Index) Restore(snapshot Snapshot) error {
	if snapshot.Version != 0 && snapshot.Version != snapshotVersion {
		return fmt.Errorf("zeromem: unsupported snapshot version %d", snapshot.Version)
	}
	if expected := strings.TrimSpace(ix.embedder.ID()); snapshot.Embedder != "" && snapshot.Embedder != expected {
		return fmt.Errorf("zeromem: snapshot embedder %q does not match %q", snapshot.Embedder, expected)
	}
	for _, item := range snapshot.Turns {
		if strings.TrimSpace(item.Turn.Text) == "" || len(item.Vector) == 0 {
			return fmt.Errorf("zeromem: invalid snapshot turn %q", item.Turn.ID)
		}
	}

	entityVectors := make(map[string][]float32, len(snapshot.Entities))
	for _, entity := range snapshot.Entities {
		canon := strings.TrimSpace(entity.Canon)
		if canon != "" {
			entityVectors[canon] = cloneVector(entity.Vector)
		}
	}

	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.resetLocked()
	for _, item := range snapshot.Turns {
		ix.appendIndexedTurnLocked(item.Turn, item.Vector, entityVectors)
	}
	ix.revision = snapshot.Revision
	if ix.revision == 0 && len(ix.turns) > 0 {
		ix.revision = uint64(len(ix.turns))
	}
	return nil
}

// RemoveSpeaker removes all turns from one source and rebuilds the derived
// views from their already persisted vectors. It is used when a durable source
// such as Transit updates or deletes records.
func (ix *Index) RemoveSpeaker(speaker string) int {
	speaker = strings.TrimSpace(speaker)
	if speaker == "" {
		return 0
	}
	snapshot := ix.Snapshot()
	entityVectors := make(map[string][]float32, len(snapshot.Entities))
	for _, entity := range snapshot.Entities {
		entityVectors[entity.Canon] = cloneVector(entity.Vector)
	}
	filtered := make([]SnapshotTurn, 0, len(snapshot.Turns))
	removed := 0
	for _, item := range snapshot.Turns {
		if strings.EqualFold(strings.TrimSpace(item.Turn.Speaker), speaker) {
			removed++
			continue
		}
		filtered = append(filtered, item)
	}
	if removed == 0 {
		return 0
	}
	snapshot.Turns = filtered
	snapshot.Revision++
	_ = ix.Restore(snapshot)
	return removed
}

// RemoveTurnIDs removes the identified turns and rebuilds the derived views
// from their persisted vectors. It is used to reconcile the cache after a
// durable source deletes or trims records.
func (ix *Index) RemoveTurnIDs(ids map[string]bool) int {
	if len(ids) == 0 {
		return 0
	}
	snapshot := ix.Snapshot()
	filtered := make([]SnapshotTurn, 0, len(snapshot.Turns))
	removed := 0
	for _, item := range snapshot.Turns {
		if item.Turn.ID != "" && ids[item.Turn.ID] {
			removed++
			continue
		}
		filtered = append(filtered, item)
	}
	if removed == 0 {
		return 0
	}
	snapshot.Turns = filtered
	snapshot.Revision++
	_ = ix.Restore(snapshot)
	return removed
}

func (ix *Index) resetLocked() {
	ix.turns = nil
	ix.turnVecs = nil
	ix.entityVecs = nil
	ix.graph = NewEntityGraph()
	ix.hier = &Hierarchy{}
	ix.bm25 = NewBM25()
	ix.sessionOrder = nil
	ix.seenTurnIDs = map[string]bool{}
	ix.sessionSeq = map[string]int64{}
}

func (ix *Index) appendIndexedTurnLocked(turn Turn, vector []float32, entityVectors map[string][]float32) {
	idx := uint32(len(ix.turns))
	entities := ix.ner.Extract(turn.Text)
	fresh := ix.graph.AddTurn(idx, entities)
	for _, entityID := range fresh {
		entity := ix.graph.Entities[entityID]
		ix.entityVecs = append(ix.entityVecs, cloneVector(entityVectors[entity.Canon]))
	}
	if turn.SessionTurn <= 0 {
		ix.sessionSeq[turn.SessionID]++
		turn.SessionTurn = ix.sessionSeq[turn.SessionID]
	} else if turn.SessionTurn > ix.sessionSeq[turn.SessionID] {
		ix.sessionSeq[turn.SessionID] = turn.SessionTurn
	}
	ix.hier.PushTurn(idx, turn.SessionID, turn.TS, vector, &ix.cfg)
	ix.bm25.AddDoc(tokenize(turn.Text))
	if !containsString(ix.sessionOrder, turn.SessionID) {
		ix.sessionOrder = append(ix.sessionOrder, turn.SessionID)
	}
	ix.turnVecs = append(ix.turnVecs, cloneVector(vector))
	ix.turns = append(ix.turns, turn)
	if turn.ID != "" {
		ix.seenTurnIDs[turn.ID] = true
	}
}

func cloneVector(vector []float32) []float32 {
	if len(vector) == 0 {
		return nil
	}
	return append([]float32(nil), vector...)
}

// Turns returns detached turn records in index order without copying the
// embedding vectors or entity graph needed for a restorable snapshot.
func (ix *Index) Turns() []Turn {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return slices.Clone(ix.turns)
}

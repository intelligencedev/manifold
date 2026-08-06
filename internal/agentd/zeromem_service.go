package agentd

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/zeromem"
	"manifold/internal/config"
	"manifold/internal/embedding"
	persist "manifold/internal/persistence"

	"github.com/rs/zerolog/log"
)

// zeroMemSyncTimeout bounds one background sync pass over a user's chat
// history.
const zeroMemSyncTimeout = 2 * time.Minute

// zeroMemService serves the zero-token evidence lane. It maintains one
// zeromem.Index per user, fed from the persisted chat history (the source of
// record). Sync runs in the background so the retrieval path stays within the
// runtime lane timeout; queries answer over whatever is indexed so far.
type zeroMemService struct {
	chat     persist.ChatStore
	embedder zeromem.Embedder
	// authEnabled controls history scoping. With auth off, chat rows are
	// persisted with a NULL user id, so store queries must not filter by the
	// engine's synthetic user id (see chatUserIDPtr for the same convention).
	authEnabled bool

	mu       sync.Mutex
	indexes  map[int64]*zeromem.Index
	syncDone map[int64]chan struct{}
}

func newZeroMemService(chat persist.ChatStore, embedCfg config.EmbeddingConfig, authEnabled bool) *zeroMemService {
	if chat == nil {
		return nil
	}
	return &zeroMemService{
		chat:        chat,
		embedder:    newZeroMemEmbedder(embedCfg),
		authEnabled: authEnabled,
		indexes:     map[int64]*zeromem.Index{},
		syncDone:    map[int64]chan struct{}{},
	}
}

// RetrieveZeroMemEvidence implements memory.ZeroMemRetriever. It kicks off a
// background history sync for the user and answers from the current index.
// When the index is still empty (first use after startup), it waits for the
// sync bounded by the lane context so small histories work on the very first
// prompt instead of returning nothing.
func (s *zeroMemService) RetrieveZeroMemEvidence(ctx context.Context, req memory.ZeroMemRequest) (memory.ZeroMemContext, error) {
	if s == nil {
		return memory.ZeroMemContext{}, nil
	}
	ix := s.indexFor(req.UserID)
	done := s.syncAsync(req.UserID)
	if ix.Stats().Turns == 0 {
		select {
		case <-done:
		case <-ctx.Done():
		}
	}

	res, err := ix.Query(ctx, req.Query, 0)
	if err != nil {
		return memory.ZeroMemContext{}, err
	}
	if len(res.Evidence) == 0 {
		return memory.ZeroMemContext{}, nil
	}
	return memory.ZeroMemContext{
		Text:  renderZeroMemSection(res),
		Items: len(res.Evidence),
	}, nil
}

func (s *zeroMemService) indexFor(userID int64) *zeromem.Index {
	s.mu.Lock()
	defer s.mu.Unlock()
	ix, ok := s.indexes[userID]
	if !ok {
		ix = zeromem.NewIndex(zeromem.DefaultConfig(), s.embedder, nil)
		s.indexes[userID] = ix
	}
	return ix
}

// syncAsync ingests chat messages not yet indexed. One sync per user runs at a
// time; the index deduplicates by message id so overlapping passes are safe.
// The returned channel closes when the in-flight (or newly started) sync pass
// finishes.
func (s *zeroMemService) syncAsync(userID int64) <-chan struct{} {
	s.mu.Lock()
	if ch, ok := s.syncDone[userID]; ok {
		s.mu.Unlock()
		return ch
	}
	ch := make(chan struct{})
	s.syncDone[userID] = ch
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.syncDone, userID)
			s.mu.Unlock()
			close(ch)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), zeroMemSyncTimeout)
		defer cancel()
		if err := s.syncUser(ctx, userID); err != nil {
			log.Warn().Err(err).Int64("user", userID).Msg("zeromem_sync_failed")
		}
	}()
	return ch
}

func (s *zeroMemService) syncUser(ctx context.Context, userID int64) error {
	ix := s.indexFor(userID)
	// Match the persistence scoping used at write time: rows carry a NULL
	// user id when auth is disabled, so a scoped query would match nothing.
	var scopedUser *int64
	if s.authEnabled {
		scopedUser = &userID
	}
	sessions, err := s.chat.ListSessionsByKind(ctx, scopedUser, persist.ChatSessionKindChat)
	if err != nil {
		return err
	}
	// Ingest chronologically so windows, episodes, and session order reflect
	// the true interaction timeline.
	sort.Slice(sessions, func(a, b int) bool {
		return sessions[a].CreatedAt.Before(sessions[b].CreatedAt)
	})
	for _, sess := range sessions {
		msgs, err := s.chat.ListMessages(ctx, scopedUser, sess.ID, 0)
		if err != nil {
			return err
		}
		sort.Slice(msgs, func(a, b int) bool {
			return msgs[a].CreatedAt.Before(msgs[b].CreatedAt)
		})
		for _, msg := range msgs {
			if msg.Role != "user" && msg.Role != "assistant" {
				continue
			}
			text := strings.TrimSpace(msg.Content)
			if text == "" {
				continue
			}
			if err := ix.IngestTurn(ctx, msg.ID, sess.ID, msg.Role, text, msg.CreatedAt.Unix()); err != nil {
				return err
			}
		}
	}
	return nil
}

// renderZeroMemSection formats the evidence set with provenance. Raw trace
// text is quoted verbatim; nothing is summarized or rewritten.
func renderZeroMemSection(res zeromem.QueryResult) string {
	var b strings.Builder
	b.WriteString("## Retrieved Conversation Evidence (Zero-Mem)\n\n")
	fmt.Fprintf(&b, "Route: %s. Verbatim excerpts from prior conversations, most relevant first.\n", res.Route)
	for _, e := range res.Evidence {
		ts := time.Unix(e.TS, 0).UTC().Format("2006-01-02")
		fmt.Fprintf(&b, "- [%s] (%s, session %s, %s): %s\n", e.Role, ts, shortSessionID(e.SessionID), e.Speaker, e.Text)
	}
	return b.String()
}

func shortSessionID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// zeroMemClientEmbedder adapts the configured embedding service to the
// zeromem.Embedder seam, normalizing vectors for cosine scoring.
type zeroMemClientEmbedder struct {
	cfg config.EmbeddingConfig

	mu  sync.Mutex
	dim int
}

func newZeroMemEmbedder(cfg config.EmbeddingConfig) zeromem.Embedder {
	if strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.Model) == "" {
		return zeromem.NewHashEmbedder()
	}
	return &zeroMemClientEmbedder{cfg: cfg}
}

func (c *zeroMemClientEmbedder) ID() string {
	return "svc-" + strings.TrimSpace(c.cfg.Model)
}

func (c *zeroMemClientEmbedder) Dim() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dim
}

func (c *zeroMemClientEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	vecs, err := embedding.EmbedText(ctx, c.cfg, texts)
	if err != nil {
		return nil, err
	}
	for _, v := range vecs {
		normalizeVec(v)
	}
	if len(vecs) > 0 {
		c.mu.Lock()
		if c.dim == 0 {
			c.dim = len(vecs[0])
		}
		c.mu.Unlock()
	}
	return vecs, nil
}

func normalizeVec(v []float32) {
	var norm float64
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	if norm <= 0 {
		return
	}
	inv := float32(1 / math.Sqrt(norm))
	for i := range v {
		v[i] *= inv
	}
}

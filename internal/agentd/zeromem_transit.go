package agentd

import (
	"context"
	"fmt"
	"strings"

	"manifold/internal/agent/memory/zeromem"
	"manifold/internal/transit"
)

func (s *zeroMemService) transitStore() transit.Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transit
}

func (s *zeroMemService) syncTransit(ctx context.Context, userID int64, ix *zeromem.Index, report *zeroMemSyncReport) error {
	store := s.transitStore()
	if store == nil {
		return nil
	}
	metadata, err := store.ListKeys(ctx, userID, transit.ListRequest{Limit: 10000})
	if err != nil {
		return fmt.Errorf("list transit memory keys: %w", err)
	}
	keys := make([]string, 0, len(metadata))
	versions := make(map[string]string, len(metadata))
	for _, item := range metadata {
		key := strings.TrimSpace(item.KeyName)
		if key == "" {
			continue
		}
		versions[key] = transitMetadataFingerprint(item)
		keys = append(keys, key)
	}
	previous := s.transitVersions(userID)
	if transitVersionsEqual(previous, versions) && !(previous == nil && ix.HasSpeaker("transit")) {
		return nil
	}
	var records []transit.Record
	if len(keys) > 0 {
		records, err = store.Get(ctx, userID, keys)
		if err != nil {
			return fmt.Errorf("load transit memory records: %w", err)
		}
	}
	if ix.HasSpeaker("transit") {
		ix.RemoveSpeaker("transit")
	}
	if len(keys) == 0 {
		s.setTransitVersions(userID, versions)
		return nil
	}
	transitSkipped := false
	for _, record := range records {
		if record.TenantID != userID || !record.Embed || strings.TrimSpace(record.KeyName) == "" {
			continue
		}
		text := formatTransitTurn(record)
		if err := ix.IngestTurn(ctx, "transit:"+record.KeyName, "transit:"+record.KeyName, "transit", text, transitTimestamp(record)); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			report.skippedTurns++
			transitSkipped = true
			if report.firstSkipErr == nil {
				report.firstSkipErr = err
			}
			continue
		}
		report.processedTurns++
	}
	if !transitSkipped {
		s.setTransitVersions(userID, versions)
	}
	return nil
}

func formatTransitTurn(record transit.Record) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Transit memory key: %s\n", record.KeyName)
	if description := strings.TrimSpace(record.Description); description != "" {
		fmt.Fprintf(&b, "Description: %s\n", description)
	}
	fmt.Fprintf(&b, "Value: %s", record.Value)
	return b.String()
}

func transitTimestamp(record transit.Record) int64 {
	ts := record.UpdatedAt
	if ts.IsZero() {
		ts = record.CreatedAt
	}
	return ts.Unix()
}

func (s *zeroMemService) transitVersions(userID int64) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneTransitVersions(s.transitVers[userID])
}

func (s *zeroMemService) setTransitVersions(userID int64, versions map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.transitVers == nil {
		s.transitVers = map[int64]map[string]string{}
	}
	s.transitVers[userID] = cloneTransitVersions(versions)
}

func cloneTransitVersions(input map[string]string) map[string]string {
	if input == nil {
		return nil
	}
	output := make(map[string]string, len(input))
	for key, fingerprint := range input {
		output[key] = fingerprint
	}
	return output
}

func transitVersionsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, fingerprint := range a {
		if b[key] != fingerprint {
			return false
		}
	}
	return true
}

func transitMetadataFingerprint(metadata transit.Metadata) string {
	return fmt.Sprintf("%d:%d:%t:%s", metadata.Version, metadata.UpdatedAt.UnixNano(), metadata.Embed, metadata.EmbedSource)
}

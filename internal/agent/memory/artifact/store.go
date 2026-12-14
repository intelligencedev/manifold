package artifact

import "context"

// Store persists immutable captured artifacts.
type Store interface {
	Init(ctx context.Context) error
	UpsertArtifact(ctx context.Context, artifact Artifact) (Artifact, error)
	GetArtifact(ctx context.Context, tenantID int64, id string) (Artifact, bool, error)
	FindByExternalID(ctx context.Context, tenantID int64, kind ArtifactKind, externalID string) ([]Artifact, error)
	SearchArtifacts(ctx context.Context, query SearchQuery) ([]SearchResult, error)
}

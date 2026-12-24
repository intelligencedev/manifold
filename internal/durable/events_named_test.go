package durable

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoreContractListTaskEventsNamed(t *testing.T) {
	t.Parallel()
	eachLocalStore(t, func(t *testing.T, store Store) {
		ctx := t.Context()
		task := mustSpawn(t, store, SpawnRequest{Name: "chat.run", UserID: contractUser})
		for _, name := range []string{"started", "metric", "metric", "finished"} {
			_, err := store.AppendTaskEvent(ctx, task.ID, name, map[string]any{"at": name})
			require.NoError(t, err)
		}
		for name, tc := range map[string]struct {
			user  int64
			names []string
			want  []string
		}{
			"keeps order":       {contractUser, []string{"finished", "started"}, []string{"started", "finished"}},
			"nothing asked for": {contractUser, nil, []string{}},
			"another account":   {contractUser + 1, []string{"started"}, []string{}},
		} {
			events, err := store.ListTaskEventsNamed(ctx, tc.user, task.ID, tc.names)
			require.NoError(t, err, name)
			got := []string{}
			for _, event := range events {
				got = append(got, event.Name)
			}
			assert.Equal(t, tc.want, got, name)
		}
	})
}

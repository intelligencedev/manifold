package browserprobe

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCatalogue(t *testing.T) {
	path := "../../internal/browser/testdata/browser-automation-scenarios.json"
	for m, n := range map[string]int{"": 44, "M0": 4, "M1": 6, "M2": 10} {
		var b bytes.Buffer
		require.NoError(t, run(path, m, &b))
		var out []scenario
		require.NoError(t, json.Unmarshal(b.Bytes(), &out))
		require.Len(t, out, n)
	}
	require.Error(t, run(path, "M9", &bytes.Buffer{}))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	for _, bad := range [][]byte{append(raw, 'x'), bytes.Replace(raw, []byte("frame-warmup"), []byte("legacy-tool"), 1), bytes.Replace(raw, []byte("launch-flags"), nil, 1), bytes.Replace(raw, []byte("M1"), []byte("M12"), 1), bytes.Replace(raw, []byte(`"oracle"`), []byte("typo"), 1)} {
		_, err = load(bytes.NewReader(bad))
		require.Error(t, err)
	}
}

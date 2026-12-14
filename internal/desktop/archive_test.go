package desktop

import (
	"bytes"
	"testing"
	"time"

	"manifold/internal/secrets"

	"github.com/stretchr/testify/require"
)

func TestDatabaseArchive(t *testing.T) {
	t.Parallel()
	codec, err := secrets.NewCodec(bytes.Repeat([]byte{1}, 32))
	require.NoError(t, err)
	wrong, err := secrets.NewCodec(bytes.Repeat([]byte{2}, 32))
	require.NoError(t, err)
	source := bytes.Repeat([]byte("marker-private\x00\xff"), 35000)
	var data bytes.Buffer
	timestamp := time.Now().UTC().Truncate(time.Second)
	write := func() [][]byte {
		data.Reset()
		require.NoError(t, sealArchive(t.Context(), codec, &data, bytes.NewReader(source), int64(len(source)), timestamp))
		require.NotContains(t, data.String(), "marker-private")
		return bytes.Split(bytes.Clone(data.Bytes()), []byte{'\n'})
	}
	blocks := write()
	other := write()
	var out bytes.Buffer
	created, err := openArchive(t.Context(), codec, &out, &data)
	require.NoError(t, err)
	require.Equal(t, timestamp, created)
	require.Equal(t, source, out.Bytes())
	for _, tc := range []string{"missing", "reordered", "other", "trailing", "key", "raw", "long", "truncated"} {
		t.Run(tc, func(t *testing.T) {
			parts := append([][]byte{}, blocks...)
			key := codec
			switch tc {
			case "missing":
				parts = parts[:len(parts)-2]
			case "reordered":
				parts[1], parts[2] = parts[2], parts[1]
			case "other":
				parts[1] = other[1]
			case "trailing":
				parts = append(parts, []byte("extra"))
			case "key":
				key = wrong
			case "raw":
				parts[1] = []byte("plain")
			case "long":
				parts[0] = bytes.Repeat([]byte("a"), 1<<20)
			case "truncated":
				parts = parts[:len(parts)-1]
			}
			out.Reset()
			_, err := openArchive(t.Context(), key, &out, bytes.NewReader(bytes.Join(parts, []byte{'\n'})))
			require.Error(t, err)
		})
	}
}

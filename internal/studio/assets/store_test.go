package assets

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// wav builds a real RIFF/WAVE file so the tests exercise the same header walk
// production does rather than a stand-in.
func wav(t *testing.T, sampleRate, channels, frames int) []byte {
	t.Helper()

	const bitDepth = 16
	byteRate := sampleRate * channels * bitDepth / 8
	dataBytes := frames * channels * bitDepth / 8

	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+dataBytes))
	b.WriteString("WAVE")
	b.WriteString("fmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint16(channels))
	binary.Write(&b, binary.LittleEndian, uint32(sampleRate))
	binary.Write(&b, binary.LittleEndian, uint32(byteRate))
	binary.Write(&b, binary.LittleEndian, uint16(channels*bitDepth/8))
	binary.Write(&b, binary.LittleEndian, uint16(bitDepth))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(dataBytes))
	b.Write(make([]byte, dataBytes))
	return b.Bytes()
}

func newStore(t *testing.T, maxBytes int64) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	return NewStore(func(context.Context, int64, string) (string, error) {
		return root, nil
	}, maxBytes), root
}

func TestPutStoresByContentHash(t *testing.T) {
	t.Parallel()

	store, root := newStore(t, 0)
	data := wav(t, 48000, 2, 4800)

	got, err := store.Put(context.Background(), 1, "song-1", bytes.NewReader(data))
	require.NoError(t, err)

	require.Len(t, got.SHA256, 64)
	require.Equal(t, int64(len(data)), got.Bytes)
	require.False(t, got.Deduplicated)
	require.Equal(t, KindAudio, got.Probe.Kind)
	require.Equal(t, 48000, got.Probe.SampleRate)
	require.Equal(t, 2, got.Probe.Channels)
	require.Equal(t, 100, got.Probe.DurationMS, "4800 frames at 48kHz is 100ms")

	// The stored name is the hash, so the same bytes always land in one place.
	require.Equal(t, filepath.Join(root, "studio", "assets", got.SHA256+".wav"), got.Path)
	require.FileExists(t, got.Path)
}

// TestPutDeduplicates: the same drum sample tends to arrive from several
// directions, and storing it twice wastes space and confuses the library.
func TestPutDeduplicates(t *testing.T) {
	t.Parallel()

	store, _ := newStore(t, 0)
	data := wav(t, 44100, 1, 441)

	first, err := store.Put(context.Background(), 1, "song-1", bytes.NewReader(data))
	require.NoError(t, err)
	second, err := store.Put(context.Background(), 1, "song-1", bytes.NewReader(data))
	require.NoError(t, err)

	require.Equal(t, first.SHA256, second.SHA256)
	require.False(t, first.Deduplicated)
	require.True(t, second.Deduplicated, "the caller should be able to say 'already imported'")
	require.Equal(t, first.Path, second.Path)
}

func TestPutRejectsOversizedFiles(t *testing.T) {
	t.Parallel()

	store, root := newStore(t, 1024)
	_, err := store.Put(context.Background(), 1, "song-1", bytes.NewReader(wav(t, 48000, 2, 4800)))
	require.ErrorIs(t, err, ErrTooLarge)

	// Nothing partial may survive a rejected upload.
	entries, err := os.ReadDir(filepath.Join(root, "studio", "assets"))
	require.NoError(t, err)
	require.Empty(t, entries, "a rejected upload must leave no file behind")
}

// TestPutIgnoresClientClaims: the declared filename and content type are
// attacker-controlled and routinely wrong even when they are not.
func TestPutRejectsContentItDoesNotRecognise(t *testing.T) {
	t.Parallel()

	store, root := newStore(t, 0)
	_, err := store.Put(context.Background(), 1, "song-1",
		strings.NewReader("this is not audio, whatever it claims to be"))
	require.ErrorIs(t, err, ErrUnsupportedType)

	entries, err := os.ReadDir(filepath.Join(root, "studio", "assets"))
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestPutRejectsEmptyFiles(t *testing.T) {
	t.Parallel()

	store, _ := newStore(t, 0)
	_, err := store.Put(context.Background(), 1, "song-1", bytes.NewReader(nil))
	require.Error(t, err)
}

func TestOpenServesStoredBytes(t *testing.T) {
	t.Parallel()

	store, _ := newStore(t, 0)
	data := wav(t, 48000, 1, 480)
	stored, err := store.Put(context.Background(), 1, "song-1", bytes.NewReader(data))
	require.NoError(t, err)

	file, size, err := store.Open(context.Background(), 1, "song-1", stored.SHA256, stored.Probe.Extension)
	require.NoError(t, err)
	defer file.Close()

	require.Equal(t, int64(len(data)), size)
	got := make([]byte, 4)
	_, err = file.Read(got)
	require.NoError(t, err)
	require.Equal(t, "RIFF", string(got))
}

// TestOpenRejectsATraversalAttempt: the stored name is built from a hash this
// package produced, but validating anyway costs nothing and the failure mode is
// reading arbitrary files.
func TestOpenRejectsATraversalAttempt(t *testing.T) {
	t.Parallel()

	store, _ := newStore(t, 0)
	for _, bad := range []string{"../../../etc/passwd", "", "not-hex", strings.Repeat("z", 64)} {
		_, _, err := store.Open(context.Background(), 1, "song-1", bad, ".wav")
		require.Error(t, err, "hash %q must be refused", bad)
	}
}

func TestRemoveIsIdempotent(t *testing.T) {
	t.Parallel()

	store, _ := newStore(t, 0)
	stored, err := store.Put(context.Background(), 1, "song-1", bytes.NewReader(wav(t, 48000, 1, 480)))
	require.NoError(t, err)

	require.NoError(t, store.Remove(context.Background(), 1, "song-1", stored.SHA256, stored.Probe.Extension))
	require.NoFileExists(t, stored.Path)

	// Rows and files are removed independently, so a second delete is normal.
	require.NoError(t, store.Remove(context.Background(), 1, "song-1", stored.SHA256, stored.Probe.Extension))
}

func TestSniff(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		data []byte
		kind Kind
		ext  string
	}{
		{"wav", wav(t, 48000, 2, 10), KindAudio, ".wav"},
		{"aiff", []byte("FORM\x00\x00\x00\x00AIFF"), KindAudio, ".aiff"},
		{"flac", []byte("fLaC\x00\x00\x00\x22"), KindAudio, ".flac"},
		{"ogg", []byte("OggS\x00\x02\x00\x00"), KindAudio, ".ogg"},
		{"mp3 with id3", []byte("ID3\x04\x00\x00\x00\x00"), KindAudio, ".mp3"},
		{"bare mp3 frame", []byte{0xFF, 0xFB, 0x90, 0x00}, KindAudio, ".mp3"},
		{"m4a", []byte("\x00\x00\x00\x20ftypM4A "), KindAudio, ".m4a"},
		{"midi", []byte("MThd\x00\x00\x00\x06"), KindMIDI, ".mid"},
		{"sfz", []byte("// a patch\n<region> sample=kick.wav"), KindSFZ, ".sfz"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			probe, err := Sniff(tt.data)
			require.NoError(t, err)
			require.Equal(t, tt.kind, probe.Kind)
			require.Equal(t, tt.ext, probe.Extension)
		})
	}
}

func TestSniffRejectsUnknownContent(t *testing.T) {
	t.Parallel()

	for _, data := range [][]byte{nil, []byte("hello"), []byte("%PDF-1.7")} {
		_, err := Sniff(data)
		require.ErrorIs(t, err, ErrUnsupportedType)
	}
}

// TestWAVHeaderWalkSkipsExtraChunks is the case a naive parser gets wrong:
// recorders routinely write LIST or bext chunks before `fmt `, and assuming the
// layout produces a confidently wrong sample rate.
func TestWAVHeaderWalkSkipsExtraChunks(t *testing.T) {
	t.Parallel()

	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(0))
	b.WriteString("WAVE")

	// An odd-sized LIST chunk, which must also exercise the pad byte.
	b.WriteString("LIST")
	binary.Write(&b, binary.LittleEndian, uint32(5))
	b.WriteString("INFOx")
	b.WriteByte(0)

	b.WriteString("fmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint16(2))
	binary.Write(&b, binary.LittleEndian, uint32(96000))
	binary.Write(&b, binary.LittleEndian, uint32(96000*4))
	binary.Write(&b, binary.LittleEndian, uint16(4))
	binary.Write(&b, binary.LittleEndian, uint16(16))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(96000*4))

	probe, err := Sniff(b.Bytes())
	require.NoError(t, err)
	require.Equal(t, 96000, probe.SampleRate, "the fmt chunk was found past the LIST chunk")
	require.Equal(t, 2, probe.Channels)
	require.Equal(t, 1000, probe.DurationMS)
}

func TestWAVWithMalformedChunkSizeDoesNotHang(t *testing.T) {
	t.Parallel()

	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(0))
	b.WriteString("WAVE")
	b.WriteString("junk")
	// A size that would wrap the offset backwards.
	binary.Write(&b, binary.LittleEndian, uint32(0xFFFFFFFF))

	probe, err := Sniff(b.Bytes())
	require.NoError(t, err, "it is still a WAVE file, just an unreadable one")
	require.Equal(t, 0, probe.SampleRate)
}

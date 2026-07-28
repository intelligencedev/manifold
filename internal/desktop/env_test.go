package desktop

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMergePATH(t *testing.T) {
	sep := string(os.PathListSeparator)
	cases := []struct {
		name              string
		current, resolved string
		want              []string
	}{
		{"resolved first then current", "/usr/bin" + sep + "/bin", "/opt/homebrew/bin" + sep + "/usr/local/bin",
			[]string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"}},
		{"dedupes overlap", "/usr/bin" + sep + "/bin", "/usr/bin" + sep + "/opt/homebrew/bin",
			[]string{"/usr/bin", "/opt/homebrew/bin", "/bin"}},
		{"drops empty entries", sep + "/bin" + sep, "/opt/homebrew/bin" + sep,
			[]string{"/opt/homebrew/bin", "/bin"}},
		{"empty resolved keeps current", "/usr/bin" + sep + "/bin", "",
			[]string{"/usr/bin", "/bin"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Split(mergePATH(tc.current, tc.resolved), sep)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestEnrichProcessPATHIsBestEffort(t *testing.T) {
	// Must never error, and must never drop the pre-existing PATH entries.
	t.Setenv("PATH", "/usr/bin"+string(os.PathListSeparator)+"/bin")
	require.NoError(t, EnrichProcessPATH())
	require.Contains(t, os.Getenv("PATH"), "/usr/bin")
	require.Contains(t, os.Getenv("PATH"), "/bin")
}

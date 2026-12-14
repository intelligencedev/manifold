package textsplitters

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestSplitByStructure(t *testing.T) {
	t.Parallel()
	repeated := "Red fox. Red fox. Blue jay. Blue jay."
	topics := []string{"Red fox. Red fox.", "Blue jay. Blue jay."}
	for _, tc := range []struct {
		name string
		cfg  Config
		text string
		want []string
	}{
		{"go", Config{Kind: KindCode, Code: CodeConfig{Language: "go"}}, "type Node struct{}\r\nfunc (n Node) Run() {}", []string{"type Node struct{}", "func (n Node) Run() {}"}},
		{"python", Config{Kind: KindCode, Code: CodeConfig{Language: "py"}}, "class C:\n    pass\ndef f():\n    pass", []string{"class C:\n    pass", "def f():\n    pass"}},
		{"ts", Config{Kind: KindCode, Code: CodeConfig{Language: "ts"}}, "function a() {}\nrun = () => 42", []string{"function a() {}", "run = () => 42"}},
		{"unknown language", Config{Kind: KindCode, Code: CodeConfig{Within: BoundaryConfig{Size: 4}}}, "one\n\ntwo\n\na\nfunc f() {}", []string{"one", "two", "a", "func f() {}"}},
		{"form feed", Config{Kind: KindLayout}, "A\fB", []string{"A", "B"}},
		{"page separator", Config{Kind: KindLayout, Layout: LayoutConfig{PageDelimiter: "==[0-9]+=="}}, "A==2====3==B", []string{"A", "B"}},
		{"blank lines", Config{Kind: KindLayout}, "A\r\n\r\n\r\nB", []string{"A", "B"}},
		{"topics", Config{Kind: KindSemantic}, repeated, topics},
		{"topic limit", Config{Kind: KindSemantic, Semantic: SemanticConfig{Window: 2, Within: BoundaryConfig{Size: 18}}}, repeated, topics},
		{"tiles", Config{Kind: KindTextTiling, TextTiling: TextTilingConfig{BlockSize: 1}}, repeated, topics},
		{"tile limit", Config{Kind: KindTextTiling, TextTiling: TextTilingConfig{BlockSize: 2, Within: BoundaryConfig{Size: 18}}}, repeated, topics},
		{"one tile", Config{Kind: KindTextTiling}, "A. B.", []string{"A. B."}},
		{"rolling", Config{Kind: KindRollingSentences, Rolling: RollingConfig{Window: 2}}, "A! B? C.", []string{"A! B?", "B? C."}},
		{"paragraphs", Config{Kind: KindParagraphs, Boundary: BoundaryConfig{Size: 6, Overlap: 1}}, "é火\n\nabcd", []string{"é火", "火\nabcd"}},
		{"tokens", Config{Kind: KindSentences, Boundary: BoundaryConfig{Size: 3, Overlap: 1, Unit: UnitTokens}}, "a b. c d.", []string{"a b.", "b.\nc d."}},
		{"hybrid", Config{Kind: KindHybrid, Boundary: BoundaryConfig{Size: 3}}, "Hi. Go!\n\nNo", []string{"Hi.", "Go!", "No"}},
		{"fallback", Config{Kind: KindRecursive, Recursive: RecursiveConfig{Fallback: FixedConfig{Size: 3}}}, "# A\n\ncafé火", []string{"# A", "caf", "é火"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp, err := NewFromConfig(tc.cfg)
			require.NoError(t, err)
			require.Equal(t, tc.want, sp.Split(tc.text))
			require.Empty(t, sp.Split(""))
		})
	}
	_, err := NewFromConfig(Config{Kind: "missing"})
	require.Error(t, err)
}

func TestSentenceSplitPreservesLeadingPunctuation(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"...", "?! Next.", "...more?", "! 你好! Sure."} {
		sp, err := NewFromConfig(Config{Kind: KindSentences})
		require.NoError(t, err)
		require.Equal(t, strings.Join(strings.Fields(text), ""), strings.Join(strings.Fields(strings.Join(sp.Split(text), "")), ""))
	}
}

func TestOverlapCannotAccumulateAcrossBoundaries(t *testing.T) {
	t.Parallel()
	sp, err := NewFromConfig(Config{Kind: KindParagraphs, Boundary: BoundaryConfig{Size: 5, Overlap: 1000}})
	require.NoError(t, err)
	chunks := sp.Split(strings.Repeat("火山\n\n", 80))
	require.NotEmpty(t, chunks)
	for _, chunk := range chunks {
		require.LessOrEqual(t, utf8.RuneCountInString(chunk), 5)
	}
}

func FuzzSentenceContent(f *testing.F) {
	for _, seed := range []string{"?!", "a!? b.", "Résumé. 火!", "\n"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		if !utf8.ValidString(input) {
			t.Skip()
		}
		sp, err := NewFromConfig(Config{Kind: KindSentences, Boundary: BoundaryConfig{Size: 12}})
		require.NoError(t, err)
		joined := strings.Join(sp.Split(input), "")
		require.Equal(t, strings.Join(strings.Fields(input), ""), strings.Join(strings.Fields(joined), ""))
	})
}

func BenchmarkParagraphOverlap(b *testing.B) {
	sp, err := NewFromConfig(Config{Kind: KindParagraphs, Boundary: BoundaryConfig{Size: 512, Overlap: 48}})
	if err != nil {
		b.Fatal(err)
	}
	text := strings.Repeat("Sample paragraph. Second sentence 火.\n\n", 512)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	for b.Loop() {
		_ = sp.Split(text)
	}
}

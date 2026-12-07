package mastery

import (
	"testing"

	"github.com/dlclark/regexp2"
)

// TestRegexp2IndexSemantics documents that regexp2 reports rune (not byte)
// offsets; the port slices strings at match offsets, which must stay
// character-based like the Python original.
func TestRegexp2IndexSemantics(t *testing.T) {
	text := "宽限期: 1250"
	m, err := regexp2.MustCompile(`[0-9]+`, regexp2.None).FindStringMatch(text)
	if err != nil || m == nil {
		t.Fatalf("no match: %v", err)
	}
	runes := []rune(text)
	if runes[m.Index] != '1' {
		t.Fatalf("regexp2 index is not rune-based: index=%d but runes[%d]=%q",
			m.Index, m.Index, string(runes[m.Index]))
	}
}

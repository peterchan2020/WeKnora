package mastery

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A posed question's key is read back onto the call that posed it, and onto no
// other: the prompt the engine keeps is the call's question argument, or the
// stem it cut where the argument echoed its own options.
func TestWasPosedFrom(t *testing.T) {
	plain := &PendingQuestion{Prompt: "What is 2 + 2?", ExpectedAnswer: "4"}
	require.True(t, plain.WasPosedFrom("What is 2 + 2?"))
	require.True(t, plain.WasPosedFrom("  What is 2 + 2?\n"), "the argument is read stripped")

	// A call made while this question was open re-presents its card and
	// registers nothing: its own question is no record's.
	require.False(t, plain.WasPosedFrom("What is 2 × 2?"))
	require.False(t, plain.WasPosedFrom("What is 2 + 2? And why?"),
		"a text that merely opens with the prompt is another question's")
	require.False(t, plain.WasPosedFrom(""), "a resume carries no question")

	// A stem that echoed its own options was cut before them: what follows
	// the prompt in the argument is that list.
	echoed := &PendingQuestion{Prompt: "Which city is the capital?", Options: []*PendingOption{
		{Label: "A", Body: "Lyon"}, {Label: "B", Body: "Paris"},
	}}
	require.True(t, echoed.WasPosedFrom("Which city is the capital?\nA. Lyon\nB. Paris"))
	require.True(t, echoed.WasPosedFrom("Which city is the capital? - A. lyon - B. PARIS"),
		"the bullets the cut left behind are not part of the stem")
	require.False(t, echoed.WasPosedFrom("Which city is the capital, and why not Lyon?"),
		"one choice mentioned is a quote, not the echoed list")

	require.False(t, (&PendingQuestion{Prompt: ""}).WasPosedFrom("anything"), "nothing posed")
	var missing *PendingQuestion
	require.False(t, missing.WasPosedFrom("anything"))
}

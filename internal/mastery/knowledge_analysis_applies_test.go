package mastery

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A route is cut from what the learner got wrong, so a problem is analysed
// only when they brought their own attempt at it; a subject to master is laid
// out as a subject, whatever small material is bound to it.
func TestOnlyAGoalWithAnAttemptIsAnalysed(t *testing.T) {
	tried := []string{
		"I want to master solving problems like this one:\n\nYesterday, Sarah collected 50 cans…\n\n" +
			"I tried this one on my own, and here is my attempt:\n\n50 + 30 = 80…",
		"我想掌握这类题的解法：\n\n昨天…\n\n我自己做了一遍，下面是我的解法：\n\n50 + 30 = 80…",
		"I got 14 hours but the answer is different. Here is my work: 14 × 45.",
		"Question 3. My solution: 4 + 3 = 7.",
		"这道题我算出来是 13，但是不对。",
	}
	for _, goal := range tried {
		require.True(t, CarriesAttempt(goal), goal)
	}
	subjects := []string{
		"Diagonalise a matrix",
		"I want to master integration by parts.",
		"学会解一元二次方程",
		"我想掌握这类题的解法",
		"I want to be able to solve problems like this correctly on my own.",
	}
	for _, goal := range subjects {
		require.False(t, CarriesAttempt(goal), goal)
	}

	// The dialogues bind one problem with its solution: analysed when the
	// learner tried it, laid out as before when they only named the subject.
	script := &outlineScript{}
	analysed := analysedRequest(script)
	require.True(t, analysisApplies(analysed), "a problem the learner tried, with its solution")
	analysed.Goal = "Diagonalise a matrix"
	require.False(t, analysisApplies(analysed), "the same material, a subject to master")
	analysed.Goal = analysedRequest(script).Goal
	analysed.Materials.Themes = []OutlineTheme{{Landmark: "Algebra", Pages: []string{"Matrices"}}}
	require.False(t, analysisApplies(analysed), "a base with a concept skeleton is laid out from it")
	analysed.Materials.Themes, analysed.Materials.Documents = nil, []string{"a.md", "b.md", "c.md"}
	require.False(t, analysisApplies(analysed), "three documents are not a problem or two")
	analysed.Materials.Documents, analysed.Revision = []string{"a.md"}, &OutlineRevision{Request: "shorter"}
	require.False(t, analysisApplies(analysed), "a revision of a route the learner was shown")
}

// The tutor's goal is its summary of what the learner wrote, and a summary
// loses the attempt: the design is shown the learner's own message beside the
// goal, and the route carries it back for the path to keep.
func TestTheDesignReadsTheLearnersOwnWords(t *testing.T) {
	const ownWords = "I got 14 hours but the answer is different. Here is my work: 14 × 45."
	design := func(t *testing.T, message string) (*DesignedOutline, []OutlineExchange) {
		t.Helper()
		script := &outlineScript{replies: []string{
			analysis("630 minutes", "wrong", "Multiplied where the minutes had to be divided.",
				region("Divide before multiplying",
					seen("Divide the minutes by the count, not multiply", "procedure", "flawed", "multiplied"))),
		}}
		request := analysedRequest(script)
		request.Goal = "The learner wants to get better at word problems about time."
		request.LearnerMessage = message
		route, err := DesignOutline(t.Context(), "path-1", request)
		require.NoError(t, err)
		return route, script.exchanges
	}

	cut, exchanges := design(t, ownWords)
	require.Len(t, exchanges, 1, "read as a problem the learner tried")
	require.Contains(t, exchanges[0].System, "read the learner's attempt")
	require.Contains(t, exchanges[0].User, "What the learner wrote: "+ownWords)
	require.NotContains(t, exchanges[0].User, "word problems about time", "the tutor's summary is not what is read")
	require.Equal(t, ownWords, cut.Opening)

	// A message with no attempt in it — the learner restated the goal, or
	// pressed a card's button — leaves the design on the goal.
	cut, exchanges = design(t, "Make the route shorter.")
	require.Contains(t, exchanges[0].System, "curriculum architect", "the goal names a subject: laid out from the material")
	require.Empty(t, cut.Opening)
}

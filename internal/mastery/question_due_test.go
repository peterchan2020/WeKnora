package mastery

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Only a step that is worked by asking owes a question: one below the gate, a
// first probe, a review that is due. Teaching, an assessed explanation, a
// question already waiting and a finished route owe none.
func TestOnlyAStepWorkedByAskingAsksForAQuestion(t *testing.T) {
	for _, action := range []string{"practice", "probe", "review"} {
		require.True(t, AsksForQuestion(action), action)
	}
	for _, action := range []string{"teach", "assess", "answer_pending", "awaiting_confirmation", "complete", ""} {
		require.False(t, AsksForQuestion(action), action)
	}
	require.Equal(t, questionPendingEN, QuestionPendingNotice("en-US"))
	require.Equal(t, questionPendingZH, QuestionPendingNotice("zh-CN"))
	require.Equal(t, questionPendingEN, QuestionPendingNotice(""), "a language nobody named reads English")
}

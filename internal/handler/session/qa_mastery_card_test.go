package session

// A mastery card's answer and skip ride with the turn as the request's own
// fields, the way a picked question's origin does.

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestQARequestCarriesTheMasteryCard(t *testing.T) {
	rc := &qaRequestContext{
		sessionID: "session", session: &types.Session{ID: "session"},
		assistantMessage: &types.Message{ID: "answer"},
		masteryAnswer:    &types.MasteryCardAnswer{QuestionID: "q-sum", Text: "4"},
		masterySkip:      &types.MasteryCardSkip{QuestionID: "q-carry"},
	}
	req := rc.buildQARequest()
	require.Equal(t, &types.MasteryCardAnswer{QuestionID: "q-sum", Text: "4"}, req.MasteryAnswer)
	require.Equal(t, &types.MasteryCardSkip{QuestionID: "q-carry"}, req.MasterySkip)

	// The wire names of the two fields, and nothing of them on an ordinary
	// message.
	body, err := json.Marshal(CreateKnowledgeQARequest{
		Query:         "4",
		MasteryAnswer: &types.MasteryCardAnswer{QuestionID: "q-sum", Text: "4"},
		MasterySkip:   &types.MasteryCardSkip{QuestionID: "q-carry"},
	})
	require.NoError(t, err)
	require.Contains(t, string(body), `"mastery_answer":{"question_id":"q-sum","text":"4"}`)
	require.Contains(t, string(body), `"mastery_skip":{"question_id":"q-carry"}`)
	plain, err := json.Marshal(CreateKnowledgeQARequest{Query: "hello"})
	require.NoError(t, err)
	require.NotContains(t, string(plain), "mastery_")

	var sent CreateKnowledgeQARequest
	require.NoError(t, json.Unmarshal(body, &sent))
	require.Equal(t, "q-sum", sent.MasteryAnswer.QuestionID)
	require.Equal(t, "q-carry", sent.MasterySkip.QuestionID)
}

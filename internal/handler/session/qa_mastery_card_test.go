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

// A choice confirmed on the card rides with the confirmed label, the learner's
// reason and the route the card was read on; a server that knows none of the
// three still reads the choice off text, which carries the label.
func TestQARequestCarriesAConfirmedChoice(t *testing.T) {
	confirmed := &types.MasteryCardAnswer{
		QuestionID: "q-tx", Text: "B", ChoiceLabel: "b", Rationale: " A ends with 600, B with 150. ", PathID: " path-1 ",
	}
	body, err := json.Marshal(CreateKnowledgeQARequest{Query: "B", MasteryAnswer: confirmed})
	require.NoError(t, err)
	require.Contains(t, string(body), `"mastery_answer":{"question_id":"q-tx","text":"B",`+
		`"choice_label":"b","rationale":" A ends with 600, B with 150. ","path_id":" path-1 "}`)

	normalized := confirmed.Normalize()
	require.Equal(t, &types.MasteryCardAnswer{
		QuestionID: "q-tx", Text: "B", ChoiceLabel: "B", Rationale: "A ends with 600, B with 150.", PathID: "path-1",
	}, normalized, "the label is read as the card spells it")

	rc := &qaRequestContext{
		sessionID: "session", session: &types.Session{ID: "session"},
		assistantMessage: &types.Message{ID: "answer"}, masteryAnswer: confirmed,
	}
	require.Equal(t, confirmed, rc.buildQARequest().MasteryAnswer, "the service takes it as it came")

	// An option confirmed with nothing written is an answer; a blank field is
	// an absent one, and neither words nor an option is nothing.
	require.NotNil(t, (&types.MasteryCardAnswer{QuestionID: "q-tx", ChoiceLabel: "B"}).Normalize())
	require.Nil(t, (&types.MasteryCardAnswer{QuestionID: "q-tx"}).Normalize())
	require.Nil(t, (&types.MasteryCardAnswer{QuestionID: " ", Text: "B"}).Normalize())
}

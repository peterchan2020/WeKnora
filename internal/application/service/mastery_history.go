package service

// What a later tutor turn reads back of the questions earlier turns posed.

import (
	"context"
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
)

// restoreMasteryKeys gives the tutor back the answer key of the questions
// earlier turns posed. A posed question's call is kept without its expected
// answer and explanation — the learner can open the trace — so replayed as it
// is stored, the tutor reads a question it could no longer explain or mark
// another answer against. The key is the path record's own, found by the id
// the question's card carries, and goes only into the call as this turn sends
// it: nothing here is stored or published. Best effort — a call whose key
// cannot be found replays as it always did.
func (s *sessionService) restoreMasteryKeys(
	ctx context.Context, history []chat.Message, tenantID uint64, userID string,
) {
	if s.masteryService == nil || userID == "" {
		return
	}
	cards := posedCards(history)
	if len(cards) == 0 {
		return
	}
	ids := make([]string, 0, len(cards))
	for _, id := range cards {
		ids = append(ids, id)
	}
	questions, err := s.masteryService.StoredQuestions(ctx, tenantID, userID, ids)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the keys of the questions earlier turns posed could not be "+
			"read; history replays without them: %v", err)
		return
	}
	for i := range history {
		if history[i].Role != "assistant" {
			continue
		}
		for j := range history[i].ToolCalls {
			call := &history[i].ToolCalls[j]
			if !tools.IsMasteryQuizTool(call.Function.Name) {
				continue
			}
			if question := questions[cards[call.ID]]; question != nil {
				call.Function.Arguments = quizCallWithKey(call.Function.Arguments, question)
			}
		}
	}
}

// posedCards is the question each mastery_quiz result in history put in front
// of the learner, by the id of the call that produced it. The card carries the
// id the server gave the question; the call's own arguments never had one.
func posedCards(history []chat.Message) map[string]string {
	cards := make(map[string]string)
	for i := range history {
		msg := &history[i]
		if msg.Role != "tool" || msg.ToolCallID == "" || !tools.IsMasteryQuizTool(msg.Name) {
			continue
		}
		var card struct {
			QuestionID string `json:"question_id"`
		}
		if json.Unmarshal([]byte(msg.Content), &card) == nil && card.QuestionID != "" {
			cards[msg.ToolCallID] = card.QuestionID
		}
	}
	return cards
}

// quizCallWithKey is a stored mastery_quiz call's arguments with the question
// as the path holds it: the answer key, and the choices in the order the
// learner saw them, since the key is a letter of that order. Only a call that
// posed this very question gets them — see PendingQuestion.WasPosedFrom.
func quizCallWithKey(argsJSON string, question *mastery.PendingQuestion) string {
	args := map[string]any{}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return argsJSON
	}
	asked, _ := args["question"].(string)
	if !question.WasPosedFrom(asked) {
		return argsJSON
	}
	args["expected_answer"] = question.ExpectedAnswer
	if question.Explanation != "" {
		args["explanation"] = question.Explanation
	}
	if len(question.Options) > 0 {
		options := make([]map[string]string, 0, len(question.Options))
		for _, option := range question.Options {
			options = append(options, map[string]string{"label": option.Label, "body": option.Body})
		}
		args["options"] = options
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return argsJSON
	}
	return string(encoded)
}

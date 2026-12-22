package service

// The tutor's tools over the real repository, with the judge's model
// scripted: what the model is asked, what is graded, what is kept when no
// verdict can be made — and what a turn on a path opens with.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// masteryJudgeRequest is one call the judge's model received.
type masteryJudgeRequest struct {
	messages []chat.Message
	options  *chat.ChatOptions
}

// fakeMasteryChat is the judge's chat model: it answers each request with the
// next scripted reply, and keeps what it was asked.
type fakeMasteryChat struct {
	replies  []string
	requests []masteryJudgeRequest
	fail     error
	// down are the calls, by their number from zero, that fail as if the model
	// could not be reached; they are kept with the rest.
	down map[int]bool
	// answer, where set, is what replies to a request from what it asked: the
	// series of a large route's milestones are asked for at once, and a
	// scripted reply cannot say which call it is for. The request is kept as
	// any other.
	answer func(prompt string) string
	// held keeps the requests: calls may come at once.
	held sync.Mutex
}

func (f *fakeMasteryChat) Chat(_ context.Context, messages []chat.Message, opts *chat.ChatOptions,
) (*types.ChatResponse, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	f.held.Lock()
	f.requests = append(f.requests, masteryJudgeRequest{messages: messages, options: opts})
	call := len(f.requests) - 1
	f.held.Unlock()
	if f.down[call] {
		return nil, errors.New("connection reset")
	}
	if f.answer != nil {
		return &types.ChatResponse{Content: f.answer(messages[len(messages)-1].Content)}, nil
	}
	if call >= len(f.replies) {
		return nil, errors.New("the scripted judge ran out of replies")
	}
	return &types.ChatResponse{Content: f.replies[call]}, nil
}

func (f *fakeMasteryChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	return nil, errors.New("the judge is never streamed")
}

func (f *fakeMasteryChat) GetModelName() string { return "the judge" }
func (f *fakeMasteryChat) GetModelID() string   { return "model-judge" }

// fakeMasteryModels is the model service: the judge's model, listed as the
// workspace's utility model unless the test says there is none.
type fakeMasteryModels struct {
	interfaces.ModelService
	chat   *fakeMasteryChat
	none   bool
	listed int
	asked  string
	// vision is whether the model can be shown an image.
	vision bool
}

func (f *fakeMasteryModels) ListModels(context.Context) ([]*types.Model, error) {
	f.listed++
	if f.none {
		return []*types.Model{}, nil
	}
	return []*types.Model{{
		ID: "model-judge", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive,
		DefaultFor: []string{"Utility"},
	}}, nil
}

func (f *fakeMasteryModels) GetChatModel(_ context.Context, id string) (chat.Chat, error) {
	f.asked = id
	return f.chat, nil
}

func (f *fakeMasteryModels) GetModelByID(context.Context, string) (*types.Model, error) {
	return &types.Model{ID: "model-judge", Parameters: types.ModelParameters{SupportsVision: f.vision}}, nil
}

// fakeMasteryKnowledgeBases names the one knowledge base a path draws on.
type fakeMasteryKnowledgeBases struct {
	interfaces.KnowledgeBaseService
}

func (f *fakeMasteryKnowledgeBases) GetKnowledgeBaseByID(_ context.Context, id string,
) (*types.KnowledgeBase, error) {
	return &types.KnowledgeBase{ID: id, Name: "Linear algebra notes"}, nil
}

// judgeFixture is a path with one memory and one concept objective.
type judgeFixture struct {
	*masteryServiceFixture
	ctx context.Context
}

func newJudgeFixture(t *testing.T) *judgeFixture {
	t.Helper()
	fixture := newMasteryServiceFixture(t)
	fixture.models.chat = &fakeMasteryChat{}
	path := fixture.create(context.Background(), "learner", "", "Diagonalise a matrix")
	require.NoError(t, fixture.service.Mutate(context.Background(), 7, path.ID,
		func(tx interfaces.MasteryPathTx) error {
			tx.Progress().Modules = []*mastery.LearningModule{{
				ID: "m1", Name: "Foundations", PassThreshold: 0.7,
				KnowledgePoints: []*mastery.KnowledgePoint{
					{ID: "kp_mem", Name: "Facts", Type: mastery.KnowledgeMemory, ModuleID: "m1"},
					{ID: "kp_con", Name: "Idea", Type: mastery.KnowledgeConcept, ModuleID: "m1",
						PrerequisiteIDs: []string{"kp_mem"}},
				},
			}}
			tx.Progress().KnowledgeTypes["kp_mem"] = mastery.KnowledgeMemory
			tx.Progress().KnowledgeTypes["kp_con"] = mastery.KnowledgeConcept
			tx.Touch()
			return nil
		}))
	_, err := fixture.service.ActivatePath(context.Background(), 7, "learner", path.ID)
	require.NoError(t, err)
	return &judgeFixture{masteryServiceFixture: fixture, ctx: context.Background()}
}

// bind puts a chat session on the path, as starting one does.
func (f *judgeFixture) bind(sessionID string) {
	f.t.Helper()
	require.NoError(f.t, f.service.(*masteryService).paths.BindSession(f.ctx,
		&types.MasteryPathSession{
			SessionID: sessionID, TenantID: 7, UserID: "learner", PathID: f.path().ID,
		}))
}

// pose registers a question on the path and puts it on the learner's card.
func (f *judgeFixture) pose(question *mastery.PendingQuestion) {
	f.t.Helper()
	require.NoError(f.t, f.service.Mutate(f.ctx, 7, f.path().ID, func(tx interfaces.MasteryPathTx) error {
		if _, _, err := mastery.RegisterQuestion(tx, question,
			mastery.RegisterParams{SessionID: "s1", TurnID: "t1"}); err != nil {
			return err
		}
		_, err := mastery.MarkQuestionAwaiting(tx, question.QuestionID, "s1", "t1")
		return err
	}))
}

// answer is the learner replying on the card, before any grading.
func (f *judgeFixture) answer(text string) {
	f.t.Helper()
	require.NoError(f.t, f.service.Mutate(f.ctx, 7, f.path().ID, func(tx interfaces.MasteryPathTx) error {
		_, err := mastery.RecordQuestionAnswer(tx, text, "", "s1", "t2")
		return err
	}))
}

func (f *judgeFixture) path() *types.MasteryPath {
	f.t.Helper()
	paths, err := f.service.ListPaths(f.ctx, 7, "learner")
	require.NoError(f.t, err)
	require.Len(f.t, paths, 1)
	return paths[0]
}

// grade is the tutor's mastery_grade call, on the learner's own message.
func (f *judgeFixture) grade(questionID, text, turn, modelID string) (*mastery.ToolOutcome, error) {
	return f.service.Grade(f.ctx, 7, f.path().ID, mastery.ToolArgs{
		"question_id": questionID, "answer": text, "_session_id": "s1", "_turn_id": turn,
	}, types.MasteryModels{Chat: modelID})
}

// assess is the tutor's mastery_assess call, on the learner's explanation.
func (f *judgeFixture) assess(knowledgePointID, explanation, turn string) (*mastery.ToolOutcome, error) {
	return f.service.Assess(f.ctx, 7, f.path().ID, mastery.ToolArgs{
		"knowledge_point_id": knowledgePointID, "_learner_message": explanation,
		"_session_id": "s1", "_turn_id": turn,
	}, types.MasteryModels{})
}

// payloadOf is what a successful tool handed back under its own name.
func payloadOf(t *testing.T, outcome *mastery.ToolOutcome, tool string) map[string]any {
	t.Helper()
	require.True(t, outcome.Success, "%s did not succeed: %s", tool, outcome.Content)
	payload, ok := outcome.Metadata[tool].(map[string]any)
	require.True(t, ok, "a %s payload", tool)
	return payload
}

var masteryCarry = &mastery.PendingQuestion{
	QuestionID: "q-carry", KnowledgePointID: "kp_mem", ModuleID: "m1",
	Prompt: "Why do we carry?", QuestionType: "open",
	ExpectedAnswer: "Because a column holds at most nine.",
}

func masteryVerdictReply(row string) string {
	return "Here is my assessment:\n```json\n" + `{"verdicts":[` + row + `]}` + "\n```"
}

// gradedAlreadyNotice is what mastery_grade appends to an engine refusal: the
// usual way there is grading what the turn already ruled on.
const gradedAlreadyNotice = " — if the learner answered on their card, the engine graded it when " +
	"this turn began and the verdict is in your briefing above. Give them feedback and carry " +
	"on; do not grade it again."

// askedItem is the one question, or objective, a judge request was about: the
// payload is the list of the items it was given.
func askedItem(t *testing.T, request masteryJudgeRequest) map[string]any {
	t.Helper()
	var payload []map[string]any
	require.NoError(t, json.Unmarshal([]byte(request.messages[1].Content), &payload))
	require.Len(t, payload, 1)
	return payload[0]
}

func TestMasteryServiceGradeSettledWithoutAModel(t *testing.T) {
	f := newJudgeFixture(t)
	f.pose(&mastery.PendingQuestion{
		QuestionID: "q-sum", KnowledgePointID: "kp_mem", ModuleID: "m1",
		Prompt: "What is 2 + 2?", QuestionType: "short", ExpectedAnswer: "4",
	})
	f.answer("4")

	outcome, err := f.grade("q-sum", "4", "t2", "")
	require.NoError(t, err)
	grade := payloadOf(t, outcome, "mastery_grade")
	require.Equal(t, true, grade["is_correct"])
	require.Equal(t, false, grade["replayed"])
	result := grade["result"].(map[string]any)
	require.Equal(t, "correct", result["result"])
	require.Equal(t, "4", result["learner_answer"])
	require.Equal(t, "quantitative", grade["gate"])
	// The objective is below its gate: the tutor goes on with it.
	next := grade["next"].(map[string]any)
	require.Equal(t, "kp_mem", next["knowledge_point_id"])
	require.Contains(t, grade["instruction"], "Say what this attempt tells you")
	// An answer the exact grader settles never reaches a model.
	require.Empty(t, f.models.chat.requests)
	require.Zero(t, f.models.listed, "the model is not even looked for")
}

func TestMasteryServiceGradeJudged(t *testing.T) {
	f := newJudgeFixture(t)
	f.pose(masteryCarry)
	f.answer("because columns overflow")
	f.models.chat.replies = []string{
		"<think>{\"draft\": true}</think>" + masteryVerdictReply(
			`{"question_id":"q-carry","result":"partial","confidence":0.9,"feedback":"Half of it.",`+
				`"missing":"the nine limit"}`),
	}

	outcome, err := f.grade("q-carry", "because columns overflow", "t2", "model-judge")
	require.NoError(t, err)
	grade := payloadOf(t, outcome, "mastery_grade")
	require.Equal(t, nil, grade["is_correct"])
	require.Equal(t, false, grade["replayed"])
	result := grade["result"].(map[string]any)
	require.Equal(t, "partial", result["result"])
	require.Equal(t, true, result["final"])
	require.Equal(t, "Half of it.", result["feedback"])
	// The key stays withheld: a non-final-looking field is not on the card,
	// and the explanation is released only as the card's own.
	// The text the model reads is the same payload as JSON.
	require.Contains(t, outcome.Content, `"result":"partial"`)

	// What the model was asked: the judge's instruction over the question
	// and the answer it committed, with the model the turn named.
	require.Equal(t, "model-judge", f.models.asked)
	require.Len(t, f.models.chat.requests, 1)
	request := f.models.chat.requests[0]
	require.Len(t, request.messages, 2)
	require.Equal(t, "system", request.messages[0].Role)
	require.Equal(t, "user", request.messages[1].Role)
	item := askedItem(t, request)
	require.Equal(t, "q-carry", item["question_id"])
	require.Equal(t, "because columns overflow", item["answer"])
	require.Equal(t, "Because a column holds at most nine.", item["expected_answer"])
	require.Equal(t, map[string]any{}, item["source_evidence"])
	public := mastery.PublicJudgeItems([]mastery.JudgeItem{mastery.NewJudgeItem(masteryCarry,
		"because columns overflow")})
	require.Equal(t, mastery.JudgeInstruction(public), request.messages[0].Content)
	require.InDelta(t, masteryJudgeTemperature, request.options.Temperature, 1e-9)
	require.Equal(t, masteryJudgeTokens, request.options.MaxTokens)
	require.Nil(t, request.options.Thinking, "the first attempt leaves reasoning to the model")
}

func TestMasteryServiceGradeRetriesAnUnreadableReplyOnce(t *testing.T) {
	f := newJudgeFixture(t)
	f.pose(masteryCarry)
	f.answer("because columns overflow")
	f.models.chat.replies = []string{
		"I cannot decide on this one.",
		masteryVerdictReply(`{"question_id":"q-carry","result":"correct","confidence":0.92,"feedback":"Sound."}`),
	}

	outcome, err := f.grade("q-carry", "because columns overflow", "t2", "")
	require.NoError(t, err)
	grade := payloadOf(t, outcome, "mastery_grade")
	require.Equal(t, "correct", grade["result"].(map[string]any)["result"])
	// Asked again, with reasoning turned off.
	require.Len(t, f.models.chat.requests, 2)
	require.NotNil(t, f.models.chat.requests[1].options.Thinking)
	require.False(t, *f.models.chat.requests[1].options.Thinking)
}

func TestMasteryServiceGradeJudgesNothingWhenTheModelCannotRule(t *testing.T) {
	cases := []struct {
		name     string
		replies  []string
		expected string
	}{
		// A reply that is no object at all leaves nothing to read, however
		// many times it is asked for: the model being unavailable, not a bad
		// response. Rows that do not rule on the question are invalid.
		{"never an object", []string{"no JSON here", "still none"},
			"Assessment is unavailable; retry. No grade was saved."},
		{"an array, not a verdict", []string{
			"[{\"question_id\":\"q-carry\"}]", "[{\"question_id\":\"q-carry\"}]"},
			"Assessment is unavailable; retry. No grade was saved."},
		{"another question's verdict", []string{masteryVerdictReply(
			`{"question_id":"q-other","result":"correct","confidence":0.9,"feedback":"ok"}`)},
			"Invalid assessment response; retry. No grade was saved."},
		{"no confidence", []string{masteryVerdictReply(
			`{"question_id":"q-carry","result":"correct","feedback":"ok"}`)},
			"Invalid assessment response; retry. No grade was saved."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newJudgeFixture(t)
			f.pose(masteryCarry)
			f.answer("because columns overflow")
			f.models.chat.replies = c.replies

			outcome, err := f.grade("q-carry", "because columns overflow", "t2", "")
			require.NoError(t, err, "a refusal is the tool's result, not a failure of the service")
			require.False(t, outcome.Success)
			require.Equal(t, c.expected+gradedAlreadyNotice, outcome.Content)
			// The answer stays committed on an open question, and no attempt
			// was recorded against the learner.
			require.NoError(t, f.service.Mutate(f.ctx, 7, f.path().ID,
				func(tx interfaces.MasteryPathTx) error {
					open := tx.ActiveInteraction()
					require.NotNil(t, open)
					require.Equal(t, mastery.InteractionAnswered, open.Status)
					require.Empty(t, open.Result)
					require.Empty(t, tx.Progress().QuizAttempts)
					return nil
				}))
		})
	}
}

func TestMasteryServiceGradeWhenTheModelFails(t *testing.T) {
	f := newJudgeFixture(t)
	f.pose(masteryCarry)
	f.answer("because columns overflow")
	f.models.chat.fail = errors.New("the provider is down")

	outcome, err := f.grade("q-carry", "because columns overflow", "t2", "")
	require.NoError(t, err)
	require.False(t, outcome.Success)
	require.Equal(t, "Assessment is unavailable; retry. No grade was saved."+gradedAlreadyNotice,
		outcome.Content)
}

func TestMasteryServiceWithoutAJudgeModel(t *testing.T) {
	f := newJudgeFixture(t)
	f.pose(masteryCarry)
	f.answer("because columns overflow")
	f.models.none = true

	_, err := f.grade("q-carry", "because columns overflow", "t2", "")
	require.ErrorIs(t, err, ErrMasteryNoJudgeModel)
}

// mastery_repair_question through the service. A correction is judged against
// the corrected key, by the model the turn named, and only a final verdict is
// re-graded on the path: a judge that cannot be reached saves nothing.
func TestMasteryServiceRepair(t *testing.T) {
	f := newJudgeFixture(t)
	f.pose(masteryCarry)
	f.answer("because columns overflow")
	f.models.chat.replies = []string{
		masteryVerdictReply(`{"question_id":"q-carry","result":"incorrect","confidence":0.9,` +
			`"feedback":"Missed the nine limit."}`),
	}
	_, err := f.grade("q-carry", "because columns overflow", "t2", "model-judge")
	require.NoError(t, err)
	f.models.chat.requests, f.models.asked = nil, ""

	correct := func(key string) (*mastery.ToolOutcome, error) {
		return f.service.Repair(f.ctx, 7, f.path().ID, mastery.ToolArgs{
			"action": "correct", "reason": "The key was too narrow.", "expected_answer": key,
			"_session_id": "s1", "_turn_id": "t3",
		}, types.MasteryModels{Chat: "model-judge"})
	}

	// The judge cannot be reached: the wrong grade stands, nothing is saved.
	f.models.chat.fail = errors.New("the provider is down")
	outcome, err := correct("Nine, then one ten.")
	require.NoError(t, err, "a refusal is the tool's result, not a failure of the service")
	require.False(t, outcome.Success)
	require.Equal(t, "Assessment is unavailable; retry. No grade was saved.", outcome.Content)
	require.NoError(t, f.service.Mutate(f.ctx, 7, f.path().ID, func(tx interfaces.MasteryPathTx) error {
		require.False(t, tx.Progress().QuizAttempts[0].IsCorrect)
		require.Len(t, tx.Progress().ErrorRecords, 1)
		return nil
	}))

	// The key corrected, the stored reply is judged again against it.
	f.models.chat.fail = nil
	f.models.chat.replies = []string{
		masteryVerdictReply(`{"question_id":"q-carry","result":"correct","confidence":0.92,` +
			`"feedback":"Sound."}`),
	}
	outcome, err = correct("Because a column overflows past nine.")
	require.NoError(t, err)
	repaired := payloadOf(t, outcome, "mastery_repair_question")
	require.Equal(t, "correct", repaired["action"])
	require.Equal(t, true, repaired["is_correct"])
	require.Equal(t, "correct", repaired["result"])
	require.Contains(t, repaired["instruction"], "The answer key was corrected")
	require.Equal(t, "model-judge", f.models.asked)
	require.Len(t, f.models.chat.requests, 1)
	item := askedItem(t, f.models.chat.requests[0])
	require.Equal(t, "Because a column overflows past nine.", item["expected_answer"])
	require.Equal(t, "because columns overflow", item["answer"])
	require.NoError(t, f.service.Mutate(f.ctx, 7, f.path().ID, func(tx interfaces.MasteryPathTx) error {
		attempts := tx.Progress().QuizAttempts
		require.Len(t, attempts, 1)
		require.True(t, attempts[0].IsCorrect)
		require.Equal(t, "graduated", tx.Progress().ErrorRecords[0].Status)
		stored := tx.GetInteraction("q-carry")
		require.Equal(t, "Because a column overflows past nine.", stored.Question.ExpectedAnswer)
		require.Equal(t, true, stored.Result["corrected"])
		return nil
	}))
}

// A void takes an open question off the learner's card — closed, and no
// longer pending — and never asks a model.
func TestMasteryServiceRepairVoidsWithoutAModel(t *testing.T) {
	f := newJudgeFixture(t)
	f.pose(masteryCarry)

	outcome, err := f.service.Repair(f.ctx, 7, f.path().ID, mastery.ToolArgs{
		"action": "void", "reason": "Ambiguous question.", "_session_id": "s1", "_turn_id": "t3",
	}, types.MasteryModels{})
	require.NoError(t, err)
	repaired := payloadOf(t, outcome, "mastery_repair_question")
	require.Equal(t, "void", repaired["action"])
	require.Equal(t, "q-carry", repaired["question_id"])
	require.Equal(t, nil, repaired["is_correct"])
	// Back to untouched, on a route designed from a goal that asked to be
	// taught: it is taught first now.
	require.Equal(t, "teach", repaired["next"].(map[string]any)["action"],
		"the objective is back to untouched")
	require.Zero(t, f.models.listed, "the model is not even looked for")

	require.NoError(t, f.service.Mutate(f.ctx, 7, f.path().ID, func(tx interfaces.MasteryPathTx) error {
		require.Nil(t, tx.ActiveInteraction())
		require.Nil(t, tx.Progress().PendingQuestion)
		require.Equal(t, mastery.InteractionAbandoned, tx.GetInteraction("q-carry").Status)
		return nil
	}))

	// Nothing is left to take an unnamed repair.
	refused, err := f.service.Repair(f.ctx, 7, f.path().ID, mastery.ToolArgs{
		"action": "void", "reason": "Once more.", "_session_id": "s1", "_turn_id": "t4",
	}, types.MasteryModels{})
	require.NoError(t, err)
	require.False(t, refused.Success)
	require.Equal(t, "No question is available to repair", refused.Content)
}

func TestMasteryServiceAssessKeepsTheExplanationForTheReply(t *testing.T) {
	f := newJudgeFixture(t)
	f.models.chat.replies = []string{
		masteryVerdictReply(`{"question_id":"kp_con","result":"partial","confidence":0.9,` +
			`"feedback":"Half.","missing":"abstraction","reference_answer":"An idea is an abstract concept."}`),
		masteryVerdictReply(`{"question_id":"kp_con","result":"correct","confidence":0.95,` +
			`"feedback":"Sound.","reference_answer":"An idea is an abstract concept."}`),
	}

	first, err := f.assess("kp_con", "a thing you think", "t1")
	require.NoError(t, err)
	receipt := payloadOf(t, first, "mastery_assess")
	require.Equal(t, "partial", receipt["result"])
	require.Equal(t, true, receipt["final"])
	require.Equal(t, "abstraction", receipt["missing"])
	// A partial verdict keeps what was graded, for the reply that completes it.
	require.Len(t, f.models.chat.requests, 1)
	item := askedItem(t, f.models.chat.requests[0])
	require.Equal(t, "a thing you think", item["answer"])
	require.Equal(t, "qualitative", item["assessment_type"])
	require.Equal(t, "Explain this objective in your own words: Idea", item["prompt"])
	require.Equal(t, []any{"Facts"}, item["out_of_scope"])

	// The reply is graded together with what was pending.
	second, err := f.assess("kp_con", "something abstract", "t2")
	require.NoError(t, err)
	final := payloadOf(t, second, "mastery_assess")
	require.Equal(t, "correct", final["result"])
	require.Equal(t, true, final["passed"])
	require.Equal(t, true, final["mastered"])
	require.Contains(t, final["instruction"], "This cleared the objective's gate")
	require.Len(t, f.models.chat.requests, 2)
	item = askedItem(t, f.models.chat.requests[1])
	require.Equal(t, "a thing you think\n\nsomething abstract", item["answer"])

	// The same turn asking again gets the verdict it already produced.
	again, err := f.assess("kp_con", "anything else", "t2")
	require.NoError(t, err)
	require.Equal(t, final, payloadOf(t, again, "mastery_assess"))
	require.Len(t, f.models.chat.requests, 2, "no model was asked again")

	// The assessment left nothing pending, and the objective's gate is cleared.
	progress, err := f.service.LoadState(f.ctx, 7, f.path().ID)
	require.NoError(t, err)
	require.True(t, progress.QualitativeMastery["kp_con"])
	require.Len(t, progress.LearningEvidence, 2)
	require.Equal(t, "a thing you think\n\nsomething abstract", progress.LearningEvidence[1].LearnerAnswer)
	require.NoError(t, f.service.Mutate(f.ctx, 7, f.path().ID, func(tx interfaces.MasteryPathTx) error {
		require.Empty(t, mastery.PendingExplanation(tx, "kp_con", "s1", ""))
		return nil
	}))
}

func TestMasteryServiceAssessKeepsTheExplanationWhenNoVerdictIsFinal(t *testing.T) {
	f := newJudgeFixture(t)
	f.models.chat.fail = errors.New("the provider is down")

	outcome, err := f.assess("kp_con", "a form with fields", "t1")
	require.NoError(t, err)
	require.False(t, outcome.Success)
	// The assessment's refusals carry no pointer to a card ruling: no turn
	// opens by assessing anything.
	require.Equal(t, "Assessment is unavailable; retry. No grade was saved.", outcome.Content)
	// The explanation is kept for a retry, on the path row.
	path := f.path()
	var kept []map[string]any
	require.NoError(t, json.Unmarshal([]byte(path.PendingExplanations), &kept))
	require.Len(t, kept, 1)
	require.Equal(t, "kp_con", kept[0]["knowledge_point_id"])
	require.Equal(t, "a form with fields", kept[0]["explanation"])
	require.Equal(t, "s1", kept[0]["session_id"])

	// A retry in another turn grades it together with what was kept.
	f.models.chat.fail = nil
	f.models.chat.replies = []string{
		masteryVerdictReply(`{"question_id":"kp_con","result":"correct","confidence":0.95,` +
			`"feedback":"Sound.","reference_answer":"An idea is an abstract concept."}`),
	}
	retried, err := f.assess("kp_con", "and validation", "t2")
	require.NoError(t, err)
	payloadOf(t, retried, "mastery_assess")
	require.Len(t, f.models.chat.requests, 1)
	item := askedItem(t, f.models.chat.requests[0])
	require.Equal(t, "a form with fields\n\nand validation", item["answer"])

	// An explanation that is not a real one is refused before any model is
	// asked, and so is an objective the quiz grades.
	refusals := []struct{ name, kp, text string }{
		{"blank", "kp_con", "  "},
		{"too long", "kp_con", strings.Repeat("x", 10001)},
		{"unknown objective", "kp_missing", "anything"},
		{"quiz-graded objective", "kp_mem", "a fact"},
		{"no objective", "", "anything"},
	}
	for _, refusal := range refusals {
		outcome, err := f.assess(refusal.kp, refusal.text, "t3")
		require.NoError(t, err, refusal.name)
		require.False(t, outcome.Success, refusal.name)
		require.NotEmpty(t, outcome.Content, refusal.name)
	}
	require.Len(t, f.models.chat.requests, 1)
}

// ── what a turn opens with ──────────────────────────────────────────────────

// theRuling is the one tool result a turn opened with.
func theRuling(t *testing.T, opening *types.MasteryTurnOpening) types.ToolCall {
	t.Helper()
	require.NotNil(t, opening)
	require.Len(t, opening.Steps, 1)
	require.Len(t, opening.Steps[0].ToolCalls, 1)
	call := opening.Steps[0].ToolCalls[0]
	// The model never made this call: its id says so, and so it publishes and
	// persists under that id.
	require.True(t, types.IsMasteryToolCallID(call.ID), call.ID)
	return call
}

func TestMasteryOpenTurnIsNothingOffAPath(t *testing.T) {
	f := newJudgeFixture(t)
	opening, err := f.service.OpenTurn(f.ctx, 7, "session-ordinary", "turn-1", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Nil(t, opening, "a chat on no path opens with nothing")
}

func TestMasteryOpenTurnSnapshot(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")
	f.pose(masteryCarry)

	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Empty(t, opening.Seed, "nothing was ruled on")
	require.Empty(t, opening.Steps)
	// The snapshot is the working brief as this turn reads it: the path by its
	// goal, the objective being worked, the question the learner has open.
	require.True(t, strings.HasPrefix(opening.Snapshot, mastery.SnapshotHeader), opening.Snapshot)
	var state map[string]any
	require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(opening.Snapshot, mastery.SnapshotHeader)), &state))
	require.Equal(t, "working_brief", state["state_scope"])
	require.Equal(t, "Diagonalise a matrix", state["goal"])
	require.Equal(t, f.path().ID, state["path_id"])
	pending := state["pending_interaction"].(map[string]any)
	require.Equal(t, "q-carry", pending["question_id"])
	require.Equal(t, "awaiting_input", pending["status"])

	// The full map names the path the way the learner knows it, the knowledge
	// base it draws on included.
	outcome, err := f.service.Status(f.ctx, 7, f.path().ID, mastery.StatusOptions{
		Now: f.service.Now(), SessionID: "s1",
	})
	require.NoError(t, err)
	status := payloadOf(t, outcome, "mastery_status")
	require.Equal(t, "Diagonalise a matrix", status["goal"])
	sources := status["sources"].([]map[string]any)
	require.Len(t, sources, 1)
	require.Equal(t, map[string]any{
		"id": "kb-1", "kind": "knowledge_base", "label": "Linear algebra notes", "available": true,
	}, sources[0])
}

func TestMasteryOpenTurnGradesTheCardAnswer(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")
	f.pose(&mastery.PendingQuestion{
		QuestionID: "q-sum", KnowledgePointID: "kp_mem", ModuleID: "m1",
		Prompt: "What is 2 + 2?", QuestionType: "short", ExpectedAnswer: "4",
		Explanation: "Two and two make four.",
	})

	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1",
		&types.MasteryCardAnswer{QuestionID: " q-sum ", Text: " 4 "}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	call := theRuling(t, opening)
	require.Equal(t, "mastery_grade", call.Name)
	require.Equal(t, map[string]any{"question_id": "q-sum", "answer": "4"}, call.Args)
	require.Equal(t, "mastery-grade-turn-1-q-sum", call.ID)
	require.True(t, call.Result.Success)
	grade, ok := call.Result.Data["mastery_grade"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, grade["is_correct"])
	result := grade["result"].(map[string]any)
	// The answer key is released with the verdict the card now shows.
	require.Equal(t, "4", result["correct_label"])
	require.Equal(t, "Two and two make four.", result["explanation"])
	// The tutor is told the ruling as fact, and what is left for it.
	require.Equal(t, mastery.GradeSeed(grade), opening.Seed)
	require.Contains(t, opening.Seed, "The engine already graded this reply; do not call mastery_grade.")
	// The snapshot the tutor opens on already shows the attempt: the objective
	// is learning, and nothing waits for an answer any more.
	require.Contains(t, opening.Snapshot, `"knowledge_point_id":"kp_mem","knowledge_point_name":"Facts"`)
	require.Contains(t, opening.Snapshot, `"mastery":0.5`)
	require.NotContains(t, opening.Snapshot, "pending_interaction")

	// The question is graded once, whoever asks again: the tutor's own call
	// replays the verdict.
	outcome, err := f.grade("q-sum", "4", "turn-1", "")
	require.NoError(t, err)
	replayed := payloadOf(t, outcome, "mastery_grade")
	require.Equal(t, true, replayed["replayed"])
	require.Equal(t, grade["result"], replayed["result"])
}

// What the route asks for as the turn opens is handed to the engine with the
// rest of the opening: a right answer on the card leaves its objective below
// the gate, and the step asks for the question that follows; a question
// already posed asks for that one's answer.
func TestMasteryOpenTurnSaysWhatTheRouteAsksForNext(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")
	f.pose(&mastery.PendingQuestion{
		QuestionID: "q-sum", KnowledgePointID: "kp_mem", ModuleID: "m1",
		Prompt: "What is 2 + 2?", QuestionType: "short", ExpectedAnswer: "4",
		Explanation: "Two and two make four.",
	})
	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1",
		&types.MasteryCardAnswer{QuestionID: "q-sum", Text: "4"}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Equal(t, "practice", opening.NextAction)
	require.Equal(t, "kp_mem", opening.NextObjective)
	require.Empty(t, opening.TeachFirst["kp_mem"], "an objective answered right waits for no teaching")

	waiting := newJudgeFixture(t)
	waiting.bind("s1")
	waiting.pose(masteryCarry)
	opening, err = waiting.service.OpenTurn(waiting.ctx, 7, "s1", "turn-1", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Equal(t, "answer_pending", opening.NextAction)
	require.Equal(t, "kp_mem", opening.NextObjective)
}

// storedInteraction is the path's question as it is kept.
func storedInteraction(t *testing.T, f *judgeFixture, questionID string) *mastery.Interaction {
	t.Helper()
	var stored *mastery.Interaction
	require.NoError(t, f.service.Mutate(f.ctx, 7, f.path().ID, func(tx interfaces.MasteryPathTx) error {
		stored = tx.GetInteraction(questionID)
		return nil
	}))
	require.NotNil(t, stored)
	return stored
}

// A card whose ruling was not final is still waiting for an answer. The reply
// to it is recorded on the question before anything rules on it, so what is
// judged is what the learner wrote now — not the help request it replaces.
func TestMasteryOpenTurnGradesTheRevisedCardAnswer(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")
	f.pose(masteryCarry)
	f.models.chat.replies = []string{
		masteryVerdictReply(`{"question_id":"q-carry","result":"ungraded","confidence":0.4,` +
			`"feedback":"That is a question, not an answer."}`),
		masteryVerdictReply(`{"question_id":"q-carry","result":"correct","confidence":0.95,` +
			`"feedback":"Sound."}`),
	}

	// The first reply asks for help: nothing is ruled final, and the card stays
	// open for the answer.
	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1",
		&types.MasteryCardAnswer{QuestionID: "q-carry", Text: "hmm, why do we carry?"}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.True(t, theRuling(t, opening).Result.Success)
	require.True(t, opening.FromCard, "an answer sent from a card asks for no route to be designed")
	require.Len(t, f.models.chat.requests, 1)
	require.Equal(t, "hmm, why do we carry?", askedItem(t, f.models.chat.requests[0])["answer"])
	open := storedInteraction(t, f, "q-carry")
	require.Equal(t, mastery.InteractionAnswered, open.Status)
	require.Equal(t, false, open.Result["final"])

	// The answer that replaces it is stored first, and is the one judged.
	const answer = "because a column holds at most nine"
	opening, err = f.service.OpenTurn(f.ctx, 7, "s1", "turn-2",
		&types.MasteryCardAnswer{QuestionID: "q-carry", Text: answer}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	call := theRuling(t, opening)
	require.True(t, call.Result.Success)
	require.Len(t, f.models.chat.requests, 2)
	require.Equal(t, answer, askedItem(t, f.models.chat.requests[1])["answer"])
	grade, ok := call.Result.Data["mastery_grade"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, grade["is_correct"])
	result := grade["result"].(map[string]any)
	require.Equal(t, "correct", result["result"])
	require.Equal(t, true, result["final"])

	// The question keeps the attempt that was ruled on.
	closed := storedInteraction(t, f, "q-carry")
	require.Equal(t, mastery.InteractionGraded, closed.Status)
	require.Equal(t, answer, closed.UserAnswer)
	require.Equal(t, "correct", closed.Result["result"])
}

func TestMasteryOpenTurnRejectsAStaleCard(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")
	f.pose(&mastery.PendingQuestion{
		QuestionID: "q-sum", KnowledgePointID: "kp_mem", ModuleID: "m1",
		Prompt: "What is 2 + 2?", QuestionType: "short", ExpectedAnswer: "4",
	})
	_, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1",
		&types.MasteryCardAnswer{QuestionID: "q-sum", Text: "4"}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)

	// A different reply to the card that was already completed is not shown
	// the earlier attempt's verdict: it is rejected, and nothing is graded.
	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-2",
		&types.MasteryCardAnswer{QuestionID: "q-sum", Text: "5"}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	call := theRuling(t, opening)
	require.Equal(t, "mastery_grade", call.Name)
	require.False(t, call.Result.Success)
	require.Equal(t, mastery.StaleCardRejection, call.Result.Error)
	detail, ok := call.Result.Data["mastery_answer_rejected"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, map[string]any{
		"question_id": "q-sum", "message": mastery.StaleCardRejection, "reason": "stale_card",
	}, detail)
	require.Equal(t, mastery.StaleCardSeed, opening.Seed)

	// The same answer again is that earlier verdict, shown as it was stored.
	repeat, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-3",
		&types.MasteryCardAnswer{QuestionID: "q-sum", Text: "4"}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.True(t, theRuling(t, repeat).Result.Success)
	require.Contains(t, repeat.Seed, "The engine already graded this reply")

	// One attempt, however many cards were answered.
	progress, err := f.service.LoadState(f.ctx, 7, f.path().ID)
	require.NoError(t, err)
	require.Len(t, progress.QuizAttempts, 1)
}

func TestMasteryOpenTurnDropsTheDeclinedQuestion(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")
	f.pose(masteryCarry)

	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1", nil,
		&types.MasteryCardSkip{QuestionID: " q-carry "}, types.MasteryModels{}, nil)
	require.NoError(t, err)
	call := theRuling(t, opening)
	require.Equal(t, "mastery_skip_question", call.Name)
	require.Equal(t, "mastery-skip-turn-1-q-carry", call.ID)
	require.True(t, call.Result.Success)
	payload, ok := call.Result.Data["mastery_skip_question"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, payload["skipped"])
	require.Equal(t, "q-carry", payload["question_id"])
	require.Equal(t, mastery.SkipSeed, opening.Seed)
	require.NotContains(t, opening.Snapshot, "pending_interaction")
	require.NoError(t, f.service.Mutate(f.ctx, 7, f.path().ID, func(tx interfaces.MasteryPathTx) error {
		require.Nil(t, tx.ActiveInteraction(), "the declined question is no longer open")
		return nil
	}))

	// Nothing is dropped for a card whose question is already gone: the card
	// shows a result of its own, and there is nothing to tell it.
	opening, err = f.service.OpenTurn(f.ctx, 7, "s1", "turn-2", nil,
		&types.MasteryCardSkip{QuestionID: masteryCarry.QuestionID}, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Empty(t, opening.Steps)
	require.Empty(t, opening.Seed)
}

func TestMasteryOpenTurnRefusesWhatItCannotRule(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")

	// A blank field is an absent one.
	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1",
		&types.MasteryCardAnswer{QuestionID: "q-sum", Text: "  "},
		&types.MasteryCardSkip{QuestionID: " "}, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Empty(t, opening.Steps)
	require.Empty(t, opening.Seed)

	// A card naming a question the path never held is a card of a route the
	// conversation has left: refused as stale, with that said, and the turn
	// goes on — the tutor explains the card is stale.
	opening, err = f.service.OpenTurn(f.ctx, 7, "s1", "turn-2",
		&types.MasteryCardAnswer{QuestionID: "q-missing", Text: "4"}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	call := theRuling(t, opening)
	require.False(t, call.Result.Success)
	require.Equal(t, mastery.StaleCardRejection, call.Result.Error)
	detail, ok := call.Result.Data["mastery_answer_rejected"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, mastery.RejectionStaleCard, detail["reason"])
	require.Equal(t, mastery.StaleCardSeed, opening.Seed)

	// So is one the judge cannot rule on yet. The question stays open for the
	// tutor's own call to ask the judge again — carrying the learner's answer,
	// which was recorded before the ruling was attempted.
	f.pose(masteryCarry)
	f.models.chat.fail = errors.New("the provider is down")
	opening, err = f.service.OpenTurn(f.ctx, 7, "s1", "turn-3",
		&types.MasteryCardAnswer{QuestionID: "q-carry", Text: "because columns overflow"}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	rejected := theRuling(t, opening)
	require.False(t, rejected.Result.Success)
	detail, ok = rejected.Result.Data["mastery_answer_rejected"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, mastery.RejectionGradeUnavailable, detail["reason"],
		"the card is told the answer was saved and may be sent again")
	// The tutor is told to rule on it itself, the answer being on the question.
	require.Equal(t, mastery.RejectionSeed(mastery.RejectionGradeUnavailable), opening.Seed)
	require.Contains(t, opening.Seed, "call mastery_grade now")
	require.Contains(t, opening.Snapshot, `"question_id":"q-carry"`)
	kept := storedInteraction(t, f, "q-carry")
	require.Equal(t, mastery.InteractionAnswered, kept.Status)
	require.Equal(t, "because columns overflow", kept.UserAnswer)
	require.Empty(t, kept.Result, "nothing was ruled")

	// The tutor's own call asks the judge about that answer.
	f.models.chat.fail = nil
	f.models.chat.replies = []string{
		masteryVerdictReply(`{"question_id":"q-carry","result":"correct","confidence":0.95,` +
			`"feedback":"Sound."}`),
	}
	outcome, err := f.grade("q-carry", "", "turn-3", "")
	require.NoError(t, err)
	payloadOf(t, outcome, "mastery_grade")
	require.Equal(t, "because columns overflow", askedItem(t, f.models.chat.requests[0])["answer"])
}

// ── what a turn closes with ──────────────────────────────────────────────────

// masterFacts clears the memory objective's gate the way the tutor's own calls
// do: three questions, each answered right.
func (f *judgeFixture) masterFacts() {
	f.t.Helper()
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("q-sum-%d", i)
		f.pose(&mastery.PendingQuestion{
			QuestionID: id, KnowledgePointID: "kp_mem", ModuleID: "m1",
			Prompt: "What is 2 + 2?", QuestionType: "short", ExpectedAnswer: "4",
		})
		outcome, err := f.grade(id, "4", fmt.Sprintf("t%d", i), "")
		require.NoError(f.t, err)
		payloadOf(f.t, outcome, "mastery_grade")
	}
}

// routeWhole is whether every objective of the fixture's route is mastered, as
// the route's map counts it.
func (f *judgeFixture) routeWhole() bool {
	f.t.Helper()
	outcome, err := f.service.Status(f.ctx, 7, f.path().ID, mastery.StatusOptions{
		Now: f.service.Now(), SessionID: "s1",
	})
	require.NoError(f.t, err)
	status := payloadOf(f.t, outcome, "mastery_status")
	overview, ok := status["map"].(map[string]any)
	require.True(f.t, ok, "an active route has a map: %v", status)
	return overview["complete"] == true
}

// statusMap is the route's map as a published status carries it.
func statusMap(t *testing.T, step *types.AgentStep) map[string]any {
	t.Helper()
	require.NotNil(t, step)
	require.Len(t, step.ToolCalls, 1)
	data := step.ToolCalls[0].Result.Data
	status, ok := data["mastery_status"].(map[string]any)
	require.True(t, ok, "a status payload: %v", data)
	overview, ok := status["map"].(map[string]any)
	require.True(t, ok, "the whole map, as the learner's card reads it: %v", status)
	return overview
}

// The tutor reads the route's status as a turn opens, so nothing else would
// tell the conversation where the turn left the route. The turn that masters
// the last objective is the one that finishes the route: it closes with the
// status read again, as the tutor's own call would show it.
func TestMasteryCloseTurnSaysWhenTheTurnFinishesTheRoute(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")

	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.False(t, opening.Complete, "nothing is mastered")

	// A turn that leaves the route as it opened has nothing to say of it.
	f.masterFacts()
	step, err := f.service.CloseTurn(f.ctx, 7, "s1", "turn-1", false)
	require.NoError(t, err)
	require.Nil(t, step, "one objective still stands between the learner and the end")

	// The last objective's explanation is accepted: the route is whole.
	f.models.chat.replies = []string{
		masteryVerdictReply(`{"question_id":"kp_con","result":"correct","confidence":0.95,` +
			`"feedback":"Sound.","reference_answer":"An idea is an abstract concept."}`),
	}
	_, err = f.assess("kp_con", "an idea is an abstract concept", "t4")
	require.NoError(t, err)
	require.True(t, f.routeWhole())

	step, err = f.service.CloseTurn(f.ctx, 7, "s1", "turn-2", false)
	require.NoError(t, err)
	call := step.ToolCalls[0]
	// The engine's own record, never the tutor's call: kept and published
	// under that id, in the shape the tutor's status call publishes.
	require.Equal(t, "mastery-status-turn-2", call.ID)
	require.True(t, types.IsMasteryToolCallID(call.ID))
	require.Equal(t, "mastery_status", call.Name)
	require.Empty(t, call.Args)
	require.True(t, call.Result.Success)
	require.Equal(t, mastery.DisplayTypeMasteryStatus, call.Result.Data["display_type"])
	overview := statusMap(t, step)
	require.Equal(t, true, overview["complete"])
	var counts struct{ Mastered, Total int }
	encoded, err := json.Marshal(overview["counts"])
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(encoded, &counts))
	require.Equal(t, struct{ Mastered, Total int }{2, 2}, counts)
	// Its text is the payload as JSON, as any tool result's is.
	var shown map[string]any
	require.NoError(t, json.Unmarshal([]byte(call.Result.Output), &shown))
	published, ok := shown["map"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, published["complete"])

	// The next turn opens on a route that is whole, and one that leaves it so
	// says nothing more: the route stands as the conversation last saw it.
	opening, err = f.service.OpenTurn(f.ctx, 7, "s1", "turn-3", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.True(t, opening.Complete)
	step, err = f.service.CloseTurn(f.ctx, 7, "s1", "turn-3", true)
	require.NoError(t, err)
	require.Nil(t, step)

	// A route that stops being whole is said the same way — a review that
	// fails drops an objective below its gate — so the conversation is not
	// left calling a route finished.
	require.NoError(t, f.service.Mutate(f.ctx, 7, f.path().ID, func(tx interfaces.MasteryPathTx) error {
		delete(tx.Progress().QualitativeMastery, "kp_con")
		tx.Touch()
		return nil
	}))
	require.False(t, f.routeWhole())
	step, err = f.service.CloseTurn(f.ctx, 7, "s1", "turn-4", true)
	require.NoError(t, err)
	call = step.ToolCalls[0]
	require.Equal(t, "mastery-status-turn-4", call.ID)
	require.Equal(t, false, statusMap(t, step)["complete"])

	// A chat on no path closes with nothing.
	step, err = f.service.CloseTurn(f.ctx, 7, "session-ordinary", "turn-5", false)
	require.NoError(t, err)
	require.Nil(t, step)
}

// The answer that masters the last objective is graded as its turn opens, so
// by the time the tutor starts the route is whole. That is still the turn
// that finished the route: it opens on where the route stood before anything
// in it touched the route, and closes with the status.
func TestMasteryOpenTurnOpensOnTheRouteBeforeItsOwnRuling(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")
	// A route of the one memory objective, two of the three answers its gate
	// asks for already given.
	require.NoError(t, f.service.Mutate(f.ctx, 7, f.path().ID, func(tx interfaces.MasteryPathTx) error {
		tx.Progress().Modules[0].KnowledgePoints = tx.Progress().Modules[0].KnowledgePoints[:1]
		delete(tx.Progress().KnowledgeTypes, "kp_con")
		tx.Touch()
		return nil
	}))
	for i := 1; i <= 2; i++ {
		id := fmt.Sprintf("q-sum-%d", i)
		f.pose(&mastery.PendingQuestion{
			QuestionID: id, KnowledgePointID: "kp_mem", ModuleID: "m1",
			Prompt: "What is 2 + 2?", QuestionType: "short", ExpectedAnswer: "4",
		})
		outcome, err := f.grade(id, "4", fmt.Sprintf("t%d", i), "")
		require.NoError(t, err)
		payloadOf(t, outcome, "mastery_grade")
	}
	require.False(t, f.routeWhole())

	// The third answer is given on the card.
	f.pose(&mastery.PendingQuestion{
		QuestionID: "q-sum-3", KnowledgePointID: "kp_mem", ModuleID: "m1",
		Prompt: "What is 2 + 2?", QuestionType: "short", ExpectedAnswer: "4",
	})
	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-3",
		&types.MasteryCardAnswer{QuestionID: "q-sum-3", Text: "4"}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.True(t, theRuling(t, opening).Result.Success)
	require.True(t, f.routeWhole(), "the ruling mastered the last objective")
	// The tutor's snapshot says so — and is not what the turn opened on.
	require.Contains(t, opening.Snapshot, `"mastered":1`)
	require.False(t, opening.Complete, "the turn opened before its ruling, on a route not whole")

	step, err := f.service.CloseTurn(f.ctx, 7, "s1", "turn-3", opening.Complete)
	require.NoError(t, err)
	require.Equal(t, "mastery-status-turn-3", step.ToolCalls[0].ID)
	require.Equal(t, true, statusMap(t, step)["complete"])
}

// A route still on the learner's card was never studied: it is not whole, and
// a turn on it closes with nothing.
func TestMasteryCloseTurnSaysNothingOfADraft(t *testing.T) {
	f := &judgeFixture{masteryServiceFixture: newMasteryServiceFixture(t), ctx: context.Background()}
	f.create(f.ctx, "learner", "", "Diagonalise a matrix")
	f.bind("s1")

	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.False(t, opening.Complete, "nothing on a draft has been studied")

	step, err := f.service.CloseTurn(f.ctx, 7, "s1", "turn-1", false)
	require.NoError(t, err)
	require.Nil(t, step)
}

// ── what a quiz call may carry ──────────────────────────────────────────────

// What the registry lets a quiz call carry is what the engine reads. Options
// reach the question card from every shape a model sends them in, not only the
// one the schema asks for: the registry refuses a shape only where the
// engine's own reader refuses it.
func TestMasteryQuizReadsEveryShapeTheRegistryLetsThrough(t *testing.T) {
	shapes := []struct{ name, options string }{
		{"label and body objects", `[{"label":"A","body":"Paris"},{"label":"B","body":"Lyon"}]`},
		{"bare strings", `["A: Paris","B: Lyon"]`},
		{"a label-to-body object", `{"A":"Paris","B":"Lyon"}`},
		{"an object sent as JSON text", `"{\"A\":\"Paris\",\"B\":\"Lyon\"}"`},
		{"a list sent as JSON text",
			`"[{\"label\":\"A\",\"body\":\"Paris\"},{\"label\":\"B\",\"body\":\"Lyon\"}]"`},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			f := newJudgeFixture(t)
			f.bind("s1")
			registry := agenttools.NewToolRegistry()
			registry.RegisterTool(agenttools.NewMasteryTool(agenttools.ToolMasteryQuiz, f.service, types.MasteryModels{}))
			ctx := context.WithValue(f.ctx, types.TenantIDContextKey, uint64(7))
			ctx = agenttools.WithToolExecContext(ctx, &agenttools.ToolExecContext{
				SessionID: "s1", AssistantMessageID: "turn-1", UserQuery: "Quiz me",
			})

			result, err := registry.ExecuteTool(ctx, agenttools.ToolMasteryQuiz, json.RawMessage(
				`{"knowledge_point_id":"kp_mem","question":"Which city is the capital of France?",`+
					`"expected_answer":"Paris","options":`+shape.options+`}`))
			require.NoError(t, err)
			require.True(t, result.Success, "%s: %s", shape.name, result.Error)

			// The card offers both choices. The engine shuffles them and issues
			// the labels by position, so what is kept is which bodies, and that
			// each has a label of its own.
			card, ok := result.Data["mastery_question"].(map[string]any)
			require.True(t, ok, "a question card: %v", result.Data)
			encoded, err := json.Marshal(card["options"])
			require.NoError(t, err)
			var options []struct{ Label, Body string }
			require.NoError(t, json.Unmarshal(encoded, &options))
			bodies := []string{}
			for _, option := range options {
				require.NotEmpty(t, option.Label, "every choice has a label of its own")
				bodies = append(bodies, option.Body)
			}
			require.ElementsMatch(t, []string{"Paris", "Lyon"}, bodies)

			// And it is a choice question the path holds open.
			questionID, _ := card["question_id"].(string)
			require.NotEmpty(t, questionID, "the card names its question: %v", card)
			open := storedInteraction(t, f, questionID)
			require.Equal(t, "choice", open.Question.QuestionType)
			require.Equal(t, mastery.InteractionAwaitingInput, open.Status)
		})
	}
}

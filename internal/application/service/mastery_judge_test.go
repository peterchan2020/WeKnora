package service

// The tutor's judge over the real repository: what the model is asked, what
// is graded, and what is kept when no verdict can be made.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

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
}

func (f *fakeMasteryChat) Chat(_ context.Context, messages []chat.Message, opts *chat.ChatOptions,
) (*types.ChatResponse, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	f.requests = append(f.requests, masteryJudgeRequest{messages: messages, options: opts})
	if len(f.requests) > len(f.replies) {
		return nil, errors.New("the scripted judge ran out of replies")
	}
	return &types.ChatResponse{Content: f.replies[len(f.requests)-1]}, nil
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

// judgeFixture is a path with one memory and one concept objective.
type judgeFixture struct {
	*masteryServiceFixture
	ctx context.Context
}

func newJudgeFixture(t *testing.T) *judgeFixture {
	t.Helper()
	fixture := newMasteryServiceFixture(t)
	fixture.chat().chat = &fakeMasteryChat{}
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

func (f *masteryServiceFixture) chat() *fakeMasteryModels {
	return f.models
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

var masteryCarry = &mastery.PendingQuestion{
	QuestionID: "q-carry", KnowledgePointID: "kp_mem", ModuleID: "m1",
	Prompt: "Why do we carry?", QuestionType: "open",
	ExpectedAnswer: "Because a column holds at most nine.",
}

func masteryVerdictReply(row string) string {
	return "Here is my assessment:\n```json\n" + `{"verdicts":[` + row + `]}` + "\n```"
}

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

	graded, replayed, err := f.service.GradeSemantic(f.ctx, 7, f.path().ID, mastery.GradeInteractionParams{
		Answer: "4", QuestionID: "q-sum", SessionID: "s1", TurnID: "t2",
	}, "")
	require.NoError(t, err)
	require.False(t, replayed)
	require.Equal(t, mastery.InteractionGraded, graded.Status)
	require.Equal(t, true, graded.Result["is_correct"])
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

	graded, replayed, err := f.service.GradeSemantic(f.ctx, 7, f.path().ID, mastery.GradeInteractionParams{
		Answer: "because columns overflow", QuestionID: "q-carry", SessionID: "s1", TurnID: "t2",
	}, "model-judge")
	require.NoError(t, err)
	require.False(t, replayed)
	require.Equal(t, mastery.InteractionGraded, graded.Status)
	require.Equal(t, "partial", graded.Result["result"])
	require.Equal(t, true, graded.Result["final"])
	require.Equal(t, "the nine limit", graded.Result["missing"])
	require.Equal(t, "Half of it.", graded.Result["feedback"])
	require.Equal(t, nil, graded.Result["is_correct"])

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

	graded, _, err := f.service.GradeSemantic(f.ctx, 7, f.path().ID, mastery.GradeInteractionParams{
		Answer: "because columns overflow", QuestionID: "q-carry", SessionID: "s1", TurnID: "t2",
	}, "")
	require.NoError(t, err)
	require.Equal(t, mastery.InteractionGraded, graded.Status)
	require.Equal(t, "correct", graded.Result["result"])
	// Asked again, with reasoning turned off.
	require.Len(t, f.models.chat.requests, 2)
	require.NotNil(t, f.models.chat.requests[1].options.Thinking)
	require.False(t, *f.models.chat.requests[1].options.Thinking)
}

func TestMasteryServiceGradeJudgesNothingWhenTheModelCannotRule(t *testing.T) {
	const (
		unavailable = "Assessment is unavailable; retry. No grade was saved."
		invalid     = "Invalid assessment response; retry. No grade was saved."
	)
	// A reply that is no object at all leaves nothing to read, however many
	// times it is asked for: that is the model being unavailable, not a bad
	// response. An object whose rows do not rule on the question is invalid.
	cases := []struct {
		name     string
		replies  []string
		expected string
	}{
		{"never an object", []string{"no JSON here", "still none"}, unavailable},
		{"an array, not a verdict", []string{
			"[{\"question_id\":\"q-carry\"}]", "[{\"question_id\":\"q-carry\"}]"}, unavailable},
		{"another question's verdict", []string{masteryVerdictReply(
			`{"question_id":"q-other","result":"correct","confidence":0.9,"feedback":"ok"}`)}, invalid},
		{"no confidence", []string{masteryVerdictReply(
			`{"question_id":"q-carry","result":"correct","feedback":"ok"}`)}, invalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newJudgeFixture(t)
			f.pose(masteryCarry)
			f.answer("because columns overflow")
			f.models.chat.replies = c.replies

			_, _, err := f.service.GradeSemantic(f.ctx, 7, f.path().ID, mastery.GradeInteractionParams{
				Answer: "because columns overflow", QuestionID: "q-carry", SessionID: "s1", TurnID: "t2",
			}, "")
			var lifecycle *mastery.InteractionError
			require.ErrorAs(t, err, &lifecycle)
			require.EqualError(t, err, c.expected, "nothing was graded")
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

	_, _, err := f.service.GradeSemantic(f.ctx, 7, f.path().ID, mastery.GradeInteractionParams{
		Answer: "because columns overflow", QuestionID: "q-carry", SessionID: "s1", TurnID: "t2",
	}, "")
	var lifecycle *mastery.InteractionError
	require.ErrorAs(t, err, &lifecycle)
	require.EqualError(t, err, "Assessment is unavailable; retry. No grade was saved.")
}

func TestMasteryServiceWithoutAJudgeModel(t *testing.T) {
	f := newJudgeFixture(t)
	f.pose(masteryCarry)
	f.models.none = true

	_, _, err := f.service.GradeSemantic(f.ctx, 7, f.path().ID, mastery.GradeInteractionParams{
		Answer: "because columns overflow", QuestionID: "q-carry", SessionID: "s1", TurnID: "t2",
	}, "")
	require.ErrorIs(t, err, ErrMasteryNoJudgeModel)
}

func TestMasteryServiceAssessKeepsTheExplanationForTheReply(t *testing.T) {
	f := newJudgeFixture(t)
	f.models.chat.replies = []string{
		masteryVerdictReply(`{"question_id":"kp_con","result":"partial","confidence":0.9,` +
			`"feedback":"Half.","missing":"abstraction","reference_answer":"An idea is an abstract concept."}`),
		masteryVerdictReply(`{"question_id":"kp_con","result":"correct","confidence":0.95,` +
			`"feedback":"Sound.","reference_answer":"An idea is an abstract concept."}`),
	}
	assess := func(turn, explanation string) (map[string]any, error) {
		return f.service.AssessQualitative(f.ctx, 7, f.path().ID, mastery.AssessQualitativeParams{
			KnowledgePointID: "kp_con", LearnerAnswer: explanation, SessionID: "s1", TurnID: turn,
		}, "")
	}

	receipt, err := assess("t1", "a thing you think")
	require.NoError(t, err)
	require.Equal(t, "partial", receipt["result"])
	require.Equal(t, true, receipt["final"])
	require.Equal(t, "abstraction", receipt["missing"])
	// A partial verdict keeps what was graded, for the reply that completes it.
	require.Len(t, f.models.chat.requests, 1)
	firstItem := askedItem(t, f.models.chat.requests[0])
	require.Equal(t, "a thing you think", firstItem["answer"])
	require.Equal(t, "qualitative", firstItem["assessment_type"])
	require.Equal(t, "Explain this objective in your own words: Idea", firstItem["prompt"])
	require.Equal(t, []any{"Facts"}, firstItem["out_of_scope"])

	// The reply is graded together with what was pending.
	receipt, err = assess("t2", "something abstract")
	require.NoError(t, err)
	require.Equal(t, "correct", receipt["result"])
	require.Len(t, f.models.chat.requests, 2)
	secondItem := askedItem(t, f.models.chat.requests[1])
	require.Equal(t, "a thing you think\n\nsomething abstract", secondItem["answer"])

	// The same turn asking again gets the verdict it already produced.
	again, err := assess("t2", "anything else")
	require.NoError(t, err)
	require.Equal(t, receipt, again)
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

	_, err := f.service.AssessQualitative(f.ctx, 7, f.path().ID, mastery.AssessQualitativeParams{
		KnowledgePointID: "kp_con", LearnerAnswer: "a form with fields", SessionID: "s1", TurnID: "t1",
	}, "")
	require.EqualError(t, err, "Assessment is unavailable; retry. No grade was saved.")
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
	_, err = f.service.AssessQualitative(f.ctx, 7, f.path().ID, mastery.AssessQualitativeParams{
		KnowledgePointID: "kp_con", LearnerAnswer: "and validation", SessionID: "s1", TurnID: "t2",
	}, "")
	require.NoError(t, err)
	require.Len(t, f.models.chat.requests, 1)
	item := askedItem(t, f.models.chat.requests[0])
	require.Equal(t, "a form with fields\n\nand validation", item["answer"])

	// An explanation that is not a real one is refused before any model is asked.
	_, err = f.service.AssessQualitative(f.ctx, 7, f.path().ID, mastery.AssessQualitativeParams{
		KnowledgePointID: "kp_con", LearnerAnswer: "  ", SessionID: "s1", TurnID: "t3",
	}, "")
	require.EqualError(t, err, "Assessment needs the actual learner explanation, at most 10000 characters.")
	_, err = f.service.AssessQualitative(f.ctx, 7, f.path().ID, mastery.AssessQualitativeParams{
		KnowledgePointID: "kp_con", LearnerAnswer: strings.Repeat("x", 10001), SessionID: "s1", TurnID: "t3",
	}, "")
	require.EqualError(t, err, "Assessment needs the actual learner explanation, at most 10000 characters.")
}

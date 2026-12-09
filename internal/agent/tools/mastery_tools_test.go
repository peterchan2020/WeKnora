package tools

// The tutor's tools as the agent registry runs them: each finds the path from
// the session's own binding, hands the engine the turn's facts in place of
// anything the model wrote, and returns what the engine reported.

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"testing"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// fakeMasteryService is the mastery service as far as the tutor's tools go: it
// records what each call reached it with and answers what the test says.
type fakeMasteryService struct {
	interfaces.MasteryService

	binding    *types.MasteryPathSession
	bindingErr error
	outcome    *mastery.ToolOutcome
	err        error

	calls  []string
	tenant uint64
	path   string
	args   mastery.ToolArgs
	status mastery.StatusOptions
	// models is how the tools handed a side call its models.
	models types.MasteryModels

	design    *types.MasteryPathDesign
	confirmed *types.MasteryPath
	session   string
	request   types.MasteryDesignRequest
	// statusErr fails the status read alone.
	statusErr error
}

func newFakeMasteryService() *fakeMasteryService {
	return &fakeMasteryService{
		binding: &types.MasteryPathSession{SessionID: "session-1", PathID: "path-1"},
		outcome: &mastery.ToolOutcome{
			Success: true, Content: "the engine's words", Metadata: map[string]any{"payload": 1},
		},
	}
}

func (f *fakeMasteryService) saw(tool string, tenantID uint64, pathID string) {
	f.calls = append(f.calls, tool)
	f.tenant, f.path = tenantID, pathID
}

func (f *fakeMasteryService) SessionPath(_ context.Context, tenantID uint64, sessionID string,
) (*types.MasteryPathSession, error) {
	f.calls = append(f.calls, "session:"+sessionID)
	f.tenant = tenantID
	return f.binding, f.bindingErr
}

func (f *fakeMasteryService) Status(_ context.Context, tenantID uint64, pathID string,
	options mastery.StatusOptions,
) (*mastery.ToolOutcome, error) {
	f.saw(ToolMasteryStatus, tenantID, pathID)
	f.status = options
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	return f.outcome, f.err
}

func (f *fakeMasteryService) Pose(_ context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs,
) (*mastery.ToolOutcome, error) {
	f.saw(ToolMasteryQuiz, tenantID, pathID)
	f.args = args
	return f.outcome, f.err
}

func (f *fakeMasteryService) Grade(_ context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs, models types.MasteryModels,
) (*mastery.ToolOutcome, error) {
	f.saw(ToolMasteryGrade, tenantID, pathID)
	f.args, f.models = args, models
	return f.outcome, f.err
}

func (f *fakeMasteryService) Assess(_ context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs, models types.MasteryModels,
) (*mastery.ToolOutcome, error) {
	f.saw(ToolMasteryAssess, tenantID, pathID)
	f.args, f.models = args, models
	return f.outcome, f.err
}

func (f *fakeMasteryService) Skip(_ context.Context, tenantID uint64, pathID string,
) (*mastery.ToolOutcome, error) {
	f.saw(ToolMasterySkipQuestion, tenantID, pathID)
	return f.outcome, f.err
}

func (f *fakeMasteryService) Defer(_ context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs,
) (*mastery.ToolOutcome, error) {
	f.saw(ToolMasteryDeferObjective, tenantID, pathID)
	f.args = args
	return f.outcome, f.err
}

func (f *fakeMasteryService) Repair(_ context.Context, tenantID uint64, pathID string,
	args mastery.ToolArgs, models types.MasteryModels,
) (*mastery.ToolOutcome, error) {
	f.saw(ToolMasteryRepairQuestion, tenantID, pathID)
	f.args, f.models = args, models
	return f.outcome, f.err
}

func (f *fakeMasteryService) DesignPath(_ context.Context, tenantID uint64, _, sessionID string,
	request types.MasteryDesignRequest,
) (*types.MasteryPathDesign, error) {
	f.saw(ToolMasteryDesignPath, tenantID, "")
	f.session, f.request = sessionID, request
	return f.design, f.err
}

func (f *fakeMasteryService) ConfirmPath(_ context.Context, tenantID uint64, _, sessionID string,
) (*types.MasteryPath, error) {
	f.saw(ToolMasteryConfirmPath, tenantID, "")
	f.session = sessionID
	return f.confirmed, f.err
}

// masteryTurn is the context a mastery tool runs in: the tenant's request, and
// the tool-exec context the engine attaches to a call of the session's turn.
func masteryTurn(sessionID, turnID, query string, tenantID uint64) context.Context {
	ctx := context.Background()
	if tenantID != 0 {
		ctx = context.WithValue(ctx, types.TenantIDContextKey, tenantID)
	}
	return WithToolExecContext(ctx, &ToolExecContext{
		SessionID: sessionID, AssistantMessageID: turnID, UserQuery: query,
	})
}

// Each tool offers what this build mounts: upstream's definitions for the
// single-question cards, with nothing a question group or a visual task would
// fill in, and — for the quiz — nothing required, since a resume carries none
// of a question's fields.
func TestMasteryToolsOfferWhatThisBuildMounts(t *testing.T) {
	for _, name := range masteryTools {
		tool := NewMasteryTool(name, nil, types.MasteryModels{})
		require.NotNil(t, tool, name)
		require.Equal(t, name, tool.Name())
		require.NotEmpty(t, tool.Description())
		require.True(t, IsMasteryTool(name))

		var schema struct {
			Type       string         `json:"type"`
			Properties map[string]any `json:"properties"`
			Required   []string       `json:"required"`
		}
		require.NoError(t, json.Unmarshal(tool.Parameters(), &schema), name)
		require.Equal(t, "object", schema.Type, name)
		for _, absent := range []string{"visual", "questions", "answers"} {
			require.NotContains(t, schema.Properties, absent, "%s must not offer %s", name, absent)
		}
		if name == ToolMasteryQuiz {
			require.Empty(t, schema.Required, "a resume names no question field")
			keys := make([]string, 0, len(schema.Properties))
			for key := range schema.Properties {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			require.Equal(t, []string{
				"difficulty", "expected_answer", "explanation", "knowledge_point_id", "options",
				"pending_action", "question", "question_type", "replace_question_id",
				"replacement_request", "resume_question_id",
			}, keys)
		}
		if name == ToolMasteryRepairQuestion {
			// What a repair cannot go without; which question, and the key
			// for a correction, the engine's own contract asks for.
			require.ElementsMatch(t, []string{"action", "reason"}, schema.Required)
			action, _ := schema.Properties["action"].(map[string]any)
			require.Equal(t, []any{"void", "correct"}, action["enum"])
		}
	}

	quiz := NewMasteryTool(ToolMasteryQuiz, nil, types.MasteryModels{}).Description()
	require.Contains(t, quiz, "THE TURN ENDS HERE")
	require.Contains(t, quiz, "sent from the card, the engine grades it as that turn begins")
	require.Contains(t, quiz, "written as an ordinary message, you grade it with mastery_grade")
	require.Contains(t, quiz, "their qualitative gate still requires the learner's own explanation")
	status := NewMasteryTool(ToolMasteryStatus, nil, types.MasteryModels{}).Description()
	require.Contains(t, status, "Use the current-turn status snapshot when supplied; otherwise call this FIRST")
	require.Contains(t, NewMasteryTool(ToolMasterySkipQuestion, nil, types.MasteryModels{}).Description(),
		"if mastery_status reports an answered interaction, retry mastery_grade first")
	require.Contains(t, NewMasteryTool(ToolMasteryRepairQuestion, nil, types.MasteryModels{}).Description(),
		"do not keep quizzing the same objective on a known-wrong key")

	require.False(t, IsMasteryTool(ToolAskUser))
	require.Nil(t, NewMasteryTool("mastery_build", nil, types.MasteryModels{}), "no tool this build does not mount")
}

// A repair is checked the way its contract reads it: an action and a reason it
// cannot go without, and which actions there are, while which question, and
// the key of a correction, are the engine's own contract to ask for, in its
// own words. The learner's message is not handed to it: the tutor says what is
// being repaired and why.
func TestMasteryRepairValidatesWhatItsContractRequires(t *testing.T) {
	cases := []struct {
		name, args, refused string
	}{
		{"no arguments", `{}`, "required parameter 'action' is missing"},
		{"a reason alone", `{"reason":"the key is wrong"}`, "required parameter 'action' is missing"},
		{"an action alone", `{"action":"void"}`, "required parameter 'reason' is missing"},
		{"an action there is no taking", `{"action":"forget","reason":"x"}`,
			"parameter 'action' must be one of [void, correct]"},
	}
	for _, tc := range cases {
		fake := newFakeMasteryService()
		registry := NewToolRegistry()
		registry.RegisterTool(NewMasteryTool(ToolMasteryRepairQuestion, fake, types.MasteryModels{}))
		result, err := registry.ExecuteTool(masteryTurn("session-1", "turn-1", "", 7),
			ToolMasteryRepairQuestion, json.RawMessage(tc.args))
		require.NoError(t, err, tc.name)
		require.False(t, result.Success, tc.name)
		require.Contains(t, result.Error, tc.refused, tc.name)
		require.Empty(t, fake.calls, "%s: nothing is read for a refused call", tc.name)
	}

	fake := newFakeMasteryService()
	registry := NewToolRegistry()
	registry.RegisterTool(NewMasteryTool(ToolMasteryRepairQuestion, fake,
		types.MasteryModels{Chat: "model-tutor"}))
	result, err := registry.ExecuteTool(masteryTurn("session-1", "turn-1", "the key is wrong", 7),
		ToolMasteryRepairQuestion, json.RawMessage(
			`{"action":"correct","reason":"  the key is wrong  ","question_id":" q-1 ","expected_answer":"five"}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Equal(t, []string{"session:session-1", ToolMasteryRepairQuestion}, fake.calls)
	require.Equal(t, mastery.ToolArgs{
		"action": "correct", "reason": "  the key is wrong  ", "question_id": " q-1 ",
		"expected_answer": "five", "_session_id": "session-1", "_turn_id": "turn-1",
	}, fake.args)
	require.Equal(t, "model-tutor", fake.models.Chat, "the tutor's model judges the corrected key")
}

// Four of the tools draw a card, and say so the way every other tool names
// its card: in the result's data. The engine's own rulings go through the
// same function, so a card reads one shape whoever produced it.
func TestMasteryToolDataNamesTheCard(t *testing.T) {
	require.Equal(t, "mastery_question", MasteryDisplayType(ToolMasteryQuiz))
	require.Equal(t, "mastery_grade", MasteryDisplayType(ToolMasteryGrade))
	require.Equal(t, "mastery_status", MasteryDisplayType(ToolMasteryStatus))
	require.Equal(t, "mastery_route", MasteryDisplayType(ToolMasteryDesignPath))
	for _, name := range []string{
		ToolMasteryConfirmPath, ToolMasteryAssess, ToolMasterySkipQuestion, ToolMasteryDeferObjective,
		ToolMasteryRepairQuestion, ToolAskUser,
	} {
		require.Empty(t, MasteryDisplayType(name), name)
	}

	data := MasteryToolData(ToolMasteryGrade, map[string]any{"mastery_grade": map[string]any{"mastered": true}})
	require.Equal(t, map[string]any{
		"display_type": "mastery_grade", "mastery_grade": map[string]any{"mastered": true},
	}, data)
	require.Equal(t, map[string]any{"display_type": "mastery_status"}, MasteryToolData(ToolMasteryStatus, nil))
	// The caller's map is left alone: the payload is the engine's.
	source := map[string]any{"mastery_quiz": "payload"}
	MasteryToolData(ToolMasteryQuiz, source)
	require.Equal(t, map[string]any{"mastery_quiz": "payload"}, source)
}

// The tools that act on the path the session is bound to do so within the
// tenant of the request, and return what the engine reported: its text for the
// model, and — for the tools a card is drawn from — the payload. The two that
// make a route are in TestMasteryRouteTools.
func TestMasteryToolActsOnTheSessionPath(t *testing.T) {
	for _, name := range masteryTools {
		if name == ToolMasteryDesignPath || name == ToolMasteryConfirmPath {
			continue
		}
		fake := newFakeMasteryService()
		tool := NewMasteryTool(name, fake, types.MasteryModels{Chat: "model-tutor"})
		result, err := tool.Execute(masteryTurn("session-1", "turn-1", "B", 7), json.RawMessage(`{}`))
		require.NoError(t, err, name)
		require.True(t, result.Success, name)
		require.Empty(t, result.Error, name)
		require.Equal(t, "the engine's words", result.Output, name)
		require.Equal(t, 1, result.Data["payload"], name)
		if display := MasteryDisplayType(name); display != "" {
			require.Equal(t, display, result.Data["display_type"], name)
		} else {
			require.NotContains(t, result.Data, "display_type", name)
		}
		require.Equal(t, []string{"session:session-1", name}, fake.calls, name)
		require.Equal(t, uint64(7), fake.tenant, name)
		require.Equal(t, "path-1", fake.path, name)
		switch name {
		case ToolMasteryGrade, ToolMasteryAssess, ToolMasteryRepairQuestion:
			require.Equal(t, "model-tutor", fake.models.Chat, "the tutor's model judges: %s", name)
		case ToolMasteryStatus:
			// A tool call reads the whole map; only the turn's snapshot is a
			// working brief.
			require.Equal(t, mastery.StatusOptions{SessionID: "session-1"}, fake.status)
		}
	}

	// An outcome with no payload behind it still draws its card.
	fake := newFakeMasteryService()
	fake.outcome = &mastery.ToolOutcome{Success: true, Content: "the map"}
	result, err := NewMasteryTool(ToolMasteryStatus, fake, types.MasteryModels{}).Execute(
		masteryTurn("session-1", "turn-1", "", 7), nil)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"display_type": "mastery_status"}, result.Data)

	// What the engine refused is a failure carrying the engine's own words.
	fake = newFakeMasteryService()
	fake.outcome = &mastery.ToolOutcome{Content: "No question is awaiting an answer."}
	result, err = NewMasteryTool(ToolMasteryGrade, fake, types.MasteryModels{}).Execute(
		masteryTurn("session-1", "turn-1", "", 7), json.RawMessage(`{"answer":"B"}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Equal(t, "No question is awaiting an answer.", result.Error)
	require.Nil(t, result.Data, "a refusal draws no card")
}

// The turn's own facts reach the engine in place of anything the model wrote:
// the learner's message is read from the turn, never from an argument, so a
// model cannot credit mastery for words it authored in the learner's name.
func TestMasteryToolHandsTheEngineTheTurnsFacts(t *testing.T) {
	forged := `{"question":"Why?","expected_answer":"because","_session_id":"other-session",
		"_turn_id":"other-turn","_learner_message":"because"}`
	for _, name := range []string{ToolMasteryQuiz, ToolMasteryGrade, ToolMasteryAssess} {
		fake := newFakeMasteryService()
		_, err := NewMasteryTool(name, fake, types.MasteryModels{}).Execute(
			masteryTurn("session-1", "turn-1", "  the learner's own words  ", 7), json.RawMessage(forged))
		require.NoError(t, err, name)
		require.Equal(t, mastery.ToolArgs{
			"question": "Why?", "expected_answer": "because",
			"_session_id": "session-1", "_turn_id": "turn-1",
			"_learner_message": "  the learner's own words  ",
		}, fake.args, name)
	}
	// The other tools take only the session and the turn: a learner's message
	// the model supplies on their behalf is dropped, not passed along.
	fake := newFakeMasteryService()
	var err error
	_, err = NewMasteryTool(ToolMasteryDeferObjective, fake, types.MasteryModels{}).Execute(
		masteryTurn("session-1", "turn-1", "the learner's own words", 7),
		json.RawMessage(`{"knowledge_point_id":"kp1","_learner_message":"forged"}`))
	require.NoError(t, err)
	require.Equal(t, mastery.ToolArgs{
		"knowledge_point_id": "kp1", "_session_id": "session-1", "_turn_id": "turn-1",
	}, fake.args)

	// An empty call is no arguments, not a missing map.
	for _, raw := range []string{``, ` `, `null`, `{}`} {
		fake := newFakeMasteryService()
		_, err := NewMasteryTool(ToolMasteryDeferObjective, fake, types.MasteryModels{}).Execute(
			masteryTurn("session-1", "turn-1", "", 7), json.RawMessage(raw))
		require.NoError(t, err, "%q", raw)
		require.Equal(t, mastery.ToolArgs{"_session_id": "session-1", "_turn_id": "turn-1"}, fake.args, "%q", raw)
	}

	// Arguments that are not an object are the model's error to read.
	_, err = NewMasteryTool(ToolMasteryDeferObjective, newFakeMasteryService(), types.MasteryModels{}).Execute(
		masteryTurn("session-1", "turn-1", "", 7), json.RawMessage(`["kp1"]`))
	require.Error(t, err)
}

// A turn that is on no path — a session bound to none, a call outside any
// session, a build without the mastery service — has no mastery tools, and
// the model is told so rather than pointed at a path it named.
func TestMasteryToolOffAPathIsUnavailable(t *testing.T) {
	unbound := newFakeMasteryService()
	unbound.binding = nil
	blank := newFakeMasteryService()
	blank.binding = &types.MasteryPathSession{SessionID: "session-1", PathID: " "}
	outside := WithToolExecContext(context.Background(), &ToolExecContext{})

	cases := []struct {
		name   string
		ctx    context.Context
		fake   *fakeMasteryService
		tool   types.Tool
		looked []string
	}{
		{"session bound to no path", masteryTurn("session-1", "turn-1", "", 7), unbound, nil,
			[]string{"session:session-1"}},
		{"binding naming no path", masteryTurn("session-1", "turn-1", "", 7), blank, nil,
			[]string{"session:session-1"}},
		{"call outside a session", outside, newFakeMasteryService(), nil, nil},
		{"call with no exec context", context.Background(), newFakeMasteryService(), nil, nil},
		{"build without the service", masteryTurn("session-1", "turn-1", "", 7), nil,
			NewMasteryTool(ToolMasteryQuiz, nil, types.MasteryModels{}), nil},
	}
	for _, tc := range cases {
		tool := tc.tool
		if tool == nil {
			tool = NewMasteryTool(ToolMasteryQuiz, tc.fake, types.MasteryModels{})
		}
		result, err := tool.Execute(tc.ctx, json.RawMessage(`{"knowledge_point_id":"path-9","question":"q"}`))
		require.NoError(t, err, tc.name)
		require.False(t, result.Success, tc.name)
		require.Equal(t, mastery.NoPathMessage, result.Error, tc.name)
		require.Equal(t, mastery.NoPathMessage, result.Output, tc.name)
		require.Nil(t, result.Data, tc.name)
		if tc.fake != nil {
			require.Equal(t, tc.looked, tc.fake.calls, "%s: only the binding was read", tc.name)
		}
	}
}

// A path that cannot be read, or an engine that reports nothing, is the
// tool's failure, named after the tool — never a result with nothing behind it.
func TestMasteryToolReportsAFailureAsTheTools(t *testing.T) {
	cases := []struct {
		name    string
		fail    func(*fakeMasteryService)
		wantErr string
	}{
		{"the binding cannot be read",
			func(f *fakeMasteryService) { f.bindingErr = errors.New("the store is down") },
			"the store is down"},
		{"the path cannot be read",
			func(f *fakeMasteryService) { f.err = errors.New("the store is down") },
			"the store is down"},
		{"the engine reports nothing",
			func(f *fakeMasteryService) { f.outcome = nil },
			"reported nothing"},
	}
	for _, tc := range cases {
		fake := newFakeMasteryService()
		tc.fail(fake)
		result, err := NewMasteryTool(ToolMasteryStatus, fake, types.MasteryModels{}).Execute(
			masteryTurn("session-1", "turn-1", "", 7), nil)
		require.Error(t, err, tc.name)
		require.ErrorContains(t, err, ToolMasteryStatus+": ", tc.name)
		require.ErrorContains(t, err, tc.wantErr, tc.name)
		require.Nil(t, result, tc.name)
	}
}

// The quiz's call is checked the way its contract reads it. Strings have to be
// strings; what is required, which labels are allowed and what a difficulty
// is worth, the engine's own contract decides — a mislabelled difficulty is
// dropped there rather than costing the call a retry — and options are read by
// the engine's own reader, in every shape it takes (DeepTutor's
// _read_choice_options). The registry's cast alone would lose two of them: a
// list the model sent as text, and an object it sent as text, which the cast
// turns into one string inside an array.
func TestMasteryQuizValidatesWhatTheContractDoesNotRead(t *testing.T) {
	const objects = `[{"body":"x","label":"A"},{"body":"y","label":"B"}]`
	cases := []struct {
		name    string
		args    string
		reached bool
		refused string
		// options is what the engine is handed, for the shapes read into one.
		options string
		// question is what the engine is handed for the question.
		question string
	}{
		{"options as objects", `{"options":` + objects + `}`, true, "", objects, ""},
		{"options as JSON text",
			`{"options":"[{\"label\":\"A\",\"body\":\"x\"},{\"label\":\"B\",\"body\":\"y\"}]"}`, true, "", objects, ""},
		{"options as an object sent as JSON text", `{"options":"{\"A\":\"x\",\"B\":\"y\"}"}`, true, "",
			`{"A":"x","B":"y"}`, ""},
		{"options as a label-to-body object", `{"options":{"A":"x","B":"y"}}`, true, "",
			`{"A":"x","B":"y"}`, ""},
		{"options as description-keyed objects",
			`{"options":[{"label":"A","description":"x"},{"key":"B","text":"y"}]}`, true, "",
			`[{"label":"A","description":"x"},{"key":"B","text":"y"}]`, ""},
		{"options as bare strings", `{"options":["A: x","B: y"]}`, true, "", `["A: x","B: y"]`, ""},
		{"an option without its body", `{"options":[{"label":"A"}]}`, true, "", `[{"label":"A"}]`, ""},
		{"options as a plain string", `{"options":"A: x"}`, false,
			"mastery_quiz.options must be an array, not a string", "", ""},
		{"options as a number", `{"options":3}`, false,
			"mastery_quiz.options must be an array of non-empty strings.", "", ""},
		{"a mislabelled difficulty", `{"difficulty":"brutal"}`, true, "", "", ""},
		{"a question_type the contract refuses", `{"question_type":"essay"}`, true, "", "", ""},
		{"no question fields", `{}`, true, "", "", ""},
		{"an action there is no taking", `{"pending_action":"delete"}`, false,
			"parameter 'pending_action' must be one of [retain, replace, resume]", "", ""},
		{"a number for a question", `{"question":42}`, true, "", "", "42"},
		{"an object for a question", `{"question":{"stem":"q"}}`, false,
			"parameter 'question' should be type 'string'", "", ""},
	}
	for _, tc := range cases {
		fake := newFakeMasteryService()
		registry := NewToolRegistry()
		registry.RegisterTool(NewMasteryTool(ToolMasteryQuiz, fake, types.MasteryModels{}))
		result, err := registry.ExecuteTool(masteryTurn("session-1", "turn-1", "", 7), ToolMasteryQuiz,
			json.RawMessage(tc.args))
		require.NoError(t, err, tc.name)
		if !tc.reached {
			require.False(t, result.Success, tc.name)
			require.Contains(t, result.Error, tc.refused, tc.name)
			require.Empty(t, fake.calls, "%s: nothing is read for a refused call", tc.name)
			continue
		}
		require.True(t, result.Success, "%s: %s", tc.name, result.Error)
		require.Equal(t, []string{"session:session-1", ToolMasteryQuiz}, fake.calls, tc.name)
		if tc.options != "" {
			got, err := json.Marshal(fake.args["options"])
			require.NoError(t, err)
			require.JSONEq(t, tc.options, string(got), tc.name)
		}
		if tc.question != "" {
			require.Equal(t, tc.question, fake.args["question"], "a number reaches the contract as its literal")
		}
	}

	// The other tools take their types from the registry's own check.
	registry := NewToolRegistry()
	fake := newFakeMasteryService()
	registry.RegisterTool(NewMasteryTool(ToolMasteryAssess, fake, types.MasteryModels{}))
	result, err := registry.ExecuteTool(masteryTurn("session-1", "turn-1", "why", 7), ToolMasteryAssess,
		json.RawMessage(`{}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Contains(t, result.Error, "required parameter 'knowledge_point_id' is missing")
	require.Empty(t, fake.calls)
	result, err = registry.ExecuteTool(masteryTurn("session-1", "turn-1", "why", 7), ToolMasteryAssess,
		json.RawMessage(`{"knowledge_point_id":"kp1","passed":"true"}`))
	require.NoError(t, err)
	require.True(t, result.Success)
	require.Equal(t, []string{"session:session-1", ToolMasteryAssess}, fake.calls)
	require.Equal(t, true, fake.args["passed"], "a boolean the model wrote as text is cast")
	require.Equal(t, "why", fake.args["_learner_message"], "the explanation graded is the learner's own")
}

// The learner's timeline keeps one line of a mastery card: what happened, not
// the payload or the guidance that came with it. The payload stays beside that
// line, and is what the tutor's history reads.
func TestMasteryHistoryKeepsWhatHappened(t *testing.T) {
	summary := "Mastery question q1 is on the learner's card (objective: Interest rates), " +
		"attempt 2 at the objective."
	question := MasteryToolData(ToolMasteryQuiz, map[string]any{
		mastery.QuestionCardKey: map[string]any{
			"question_id": "q1", "prompt": "Which rate applies?", "attempt": 2,
			"objective": map[string]any{"id": "kp1", "name": "Interest rates"},
		},
		"mastery_quiz": map[string]any{"status": "registered"},
	})
	require.Equal(t, summary, compactToolSummary(true, "", question))
	// An objective with no name of its own is still told apart by its id.
	require.Equal(t, "Mastery question q2 is on the learner's card (objective: kp9).",
		compactToolSummary(true, "", MasteryToolData(ToolMasteryQuiz, map[string]any{
			mastery.QuestionCardKey: map[string]any{
				"question_id": "q2", "objective": map[string]any{"id": "kp9"},
			},
		})))

	grade := MasteryToolData(ToolMasteryGrade, map[string]any{
		ToolMasteryGrade: map[string]any{
			"is_correct": false, "mastery": 0.4, "threshold": 0.8, "gate": "memory", "mastered": false,
			"instruction": "Say what this attempt tells you ... then keep going ...",
			"result":      map[string]any{"question_id": "q1", "result": "incorrect", "explanation": "the key"},
		},
	})
	require.Equal(t, "Mastery question q1 was graded incorrect; objective mastery 0.4 against 0.8 "+
		"on the memory gate, mastered false.", compactToolSummary(true, "", grade))

	// With no verdict of its own named, the correctness says it; a nil is a
	// reply that was not graded.
	unreadable := MasteryToolData(ToolMasteryGrade, map[string]any{ToolMasteryGrade: map[string]any{
		"replayed": true, "result": map[string]any{"question_id": "q1", "is_correct": nil},
	}})
	require.Equal(t, "Mastery question q1 was graded ungraded (the verdict already stored).",
		compactToolSummary(true, "", unreadable))

	require.Equal(t, "Mastery path status read (payload omitted from history)",
		compactToolSummary(true, "", MasteryToolData(ToolMasteryStatus, nil)))
	require.Equal(t, "Error: No mastery path is active on this turn; mastery tools are unavailable.",
		compactToolSummary(false, mastery.NoPathMessage, nil))

	// A stored step loses the answer key with the rest of the call, keeps the
	// card a reload renders, and shows the one line on the learner's timeline.
	stored := SanitizeAgentStepsForStorage([]types.AgentStep{{
		ToolCalls: []types.ToolCall{{
			ID: "call-1", Name: ToolMasteryQuiz,
			Args: map[string]any{"question": "Which rate applies?", "expected_answer": "12.5%"},
			Result: &types.ToolResult{
				Success: true,
				Output:  "The question is on the learner's answer card and this turn ends here. ...",
				Data:    question,
			},
		}},
	}})[0].ToolCalls[0]
	require.Nil(t, stored.Args["expected_answer"])
	require.Equal(t, summary, stored.Result.Output)
	require.Equal(t, "mastery_question", stored.Result.Data["display_type"])
	// The tutor's history reads the card itself.
	require.JSONEq(t, `{"question_id":"q1","prompt":"Which rate applies?","attempt":2,`+
		`"objective":{"id":"kp1","name":"Interest rates"}}`,
		CompactToolOutputForHistory(ToolMasteryQuiz, stored.Result))
}

// A later turn reads what a mastery call said, not only that it happened: the
// feedback a ruling gave and the answer it ruled on, the path as the last
// status read showed it. It is the payload the model was handed when the call
// ran, rebuilt from what storage kept — so a step stored before this read the
// same way as one stored now.
func TestMasteryHistoryReadsThePayloads(t *testing.T) {
	status := map[string]any{"status": "active", "map": map[string]any{
		"modules": []any{map[string]any{"id": "m1", "name": "Foundations"}},
	}}
	ruling := map[string]any{
		"is_correct": false, "mastery": 0.4, "threshold": 0.8, "gate": "memory",
		"instruction": "Say what this attempt tells you, then keep going.",
		"result": map[string]any{
			"question_id": "q1", "result": "incorrect", "learner_answer": "12%",
			"feedback":     "The rate applies to the whole sum, not to one column.",
			"correct_body": "12.5%", "explanation": "0.125 of the total.",
		},
	}
	designed := map[string]any{"status": "draft", "path_id": "path-1", "module_count": 3}
	card := map[string]any{"question_id": "q1", "prompt": "Which rate applies?"}
	steps := SanitizeAgentStepsForStorage([]types.AgentStep{{ToolCalls: []types.ToolCall{
		{ID: "call-1", Name: ToolMasteryStatus, Result: &types.ToolResult{
			Success: true, Output: masteryJSON(status),
			Data: MasteryToolData(ToolMasteryStatus, map[string]any{ToolMasteryStatus: status}),
		}},
		{ID: "call-2", Name: ToolMasteryQuiz, Result: &types.ToolResult{
			Success: true, Output: "The question is on the learner's answer card and this turn ends here.",
			Data: MasteryToolData(ToolMasteryQuiz, map[string]any{mastery.QuestionCardKey: card}),
		}},
		{ID: "call-3", Name: ToolMasteryGrade, Result: &types.ToolResult{
			Success: true, Output: masteryJSON(ruling),
			Data: MasteryToolData(ToolMasteryGrade, map[string]any{ToolMasteryGrade: ruling}),
		}},
		{ID: "call-4", Name: ToolMasteryDesignPath, Result: &types.ToolResult{
			Success: true, Data: MasteryToolData(ToolMasteryDesignPath, map[string]any{masteryDesignKey: designed}),
		}},
		{ID: "call-5", Name: ToolMasteryStatus, Result: &types.ToolResult{
			Success: false, Output: mastery.NoPathMessage, Error: mastery.NoPathMessage,
		}},
	}}})[0].ToolCalls

	// What the learner's timeline shows is still one line each.
	require.Equal(t, "Mastery path status read (payload omitted from history)", steps[0].Result.Output)

	history := func(i int) string {
		return CompactToolOutputForHistory(steps[i].Name, steps[i].Result)
	}
	require.JSONEq(t, masteryJSON(status), history(0))
	require.JSONEq(t, masteryJSON(card), history(1))
	require.JSONEq(t, masteryJSON(ruling), history(2), "the feedback and the ruled answer are the tutor's to reread")
	require.JSONEq(t, masteryJSON(map[string]any{masteryDesignKey: designed, "note": masteryDesignNote}), history(3))

	// A result with no payload beside it reads the line the timeline does, and
	// a failed call keeps its own message.
	require.Equal(t, "Mastery path status read (payload omitted from history)",
		CompactToolOutputForHistory(ToolMasteryStatus,
			&types.ToolResult{Success: true, Data: MasteryToolData(ToolMasteryStatus, nil)}))
	require.Equal(t, "Tool completed (mastery_question; payload omitted from history)",
		CompactToolOutputForHistory(ToolMasteryQuiz, &types.ToolResult{
			Success: true, Data: MasteryToolData(ToolMasteryQuiz, nil),
		}))
	require.Equal(t, mastery.NoPathMessage, history(4))
}

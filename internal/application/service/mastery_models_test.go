package service

// How a mastery turn's side calls reach a model, as the tutoring agent holds
// them: which model designs a route and which rules on an answer, and how each
// is asked — over the scripted model, with nothing real asked.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// masterySetting is a temperature an agent set.
func masterySetting(value float64) *float64 { return &value }

// A route is designed by the model the agent chose for it, else by the one
// tutoring the turn, and asked as the agent set it — else as shipped.
func TestMasteryServiceDesignPathAsksTheModelsTheAgentChose(t *testing.T) {
	f := newBuildFixture(t)
	f.model.replies = []string{designedRoute, designedRoute}
	ctx := context.Background()
	design := func(sessionID string, models types.MasteryModels) {
		_, err := f.service.DesignPath(ctx, 7, "learner", sessionID, types.MasteryDesignRequest{
			Goal: "Master linear algebra", Materials: theBase(), Models: models,
		})
		require.NoError(t, err)
	}

	// The tutor's own model designs, as shipped.
	design("s1", types.MasteryModels{Chat: "model-tutor"})
	require.Equal(t, "model-tutor", f.models.asked, "the tutor's model is taken as it is")
	require.Zero(t, f.models.listed, "the workspace's models are not even listed")
	shipped := f.model.requests[0].options
	require.InDelta(t, masteryOutlineTemperature, shipped.Temperature, 1e-9)
	require.Equal(t, masteryOutlineTokens, shipped.MaxTokens)

	// The agent's own model for the route, asked as it set.
	design("s2", types.MasteryModels{Chat: "model-tutor", Settings: &types.MasteryConfig{
		OutlineModelID: "model-outline", OutlineTemperature: masterySetting(0.9), OutlineMaxTokens: 2048,
	}})
	require.Equal(t, "model-outline", f.models.asked)
	chosen := f.model.requests[1].options
	require.InDelta(t, 0.9, chosen.Temperature, 1e-9)
	require.Equal(t, 2048, chosen.MaxTokens)
}

// A route drafted from no conversation — over REST — has no tutor to follow,
// and takes the workspace's utility model, as shipped.
func TestMasteryServiceDraftPathTakesTheUtilityModel(t *testing.T) {
	f := newBuildFixture(t)
	f.model.replies = []string{designedRoute}

	_, err := f.draft("Linear algebra", "Master linear algebra")
	require.NoError(t, err)
	require.Equal(t, 1, f.models.listed, "the workspace's utility model is looked for")
	require.Equal(t, "model-judge", f.models.asked)
	require.Len(t, f.model.requests, 1)
	require.InDelta(t, masteryOutlineTemperature, f.model.requests[0].options.Temperature, 1e-9)
	require.Equal(t, masteryOutlineTokens, f.model.requests[0].options.MaxTokens)
}

// An image is read for a design by the model that designs, asked as the agent
// set it — else as shipped.
func TestMasteryServiceDesignPathReadsImagesAsTheAgentSetIt(t *testing.T) {
	f := newBuildFixture(t)
	f.models.vision = true
	f.model.replies = []string{"A 2x2 matrix.", uploadedRoute, "A 2x2 matrix.", uploadedRoute}
	ctx := context.Background()
	only := &types.MasteryMaterials{Images: []types.MasteryImage{{Name: "Image", URL: "data:image/png;base64,AAAA"}}}
	design := func(sessionID string, settings *types.MasteryConfig) {
		_, err := f.service.DesignPath(ctx, 7, "learner", sessionID, types.MasteryDesignRequest{
			Goal: "Master this", Materials: only,
			Models: types.MasteryModels{Chat: "model-tutor", Settings: settings},
		})
		require.NoError(t, err)
	}

	design("s1", nil)
	require.Len(t, f.model.requests, 2)
	read := f.model.requests[0].options
	require.InDelta(t, masteryImageCall.Temperature, read.Temperature, 1e-9)
	require.Equal(t, masteryImageCall.MaxTokens, read.MaxTokens)

	design("s2", &types.MasteryConfig{ImageTemperature: masterySetting(0.7), ImageMaxTokens: 900})
	require.Len(t, f.model.requests, 4)
	read = f.model.requests[2].options
	require.InDelta(t, 0.7, read.Temperature, 1e-9)
	require.Equal(t, 900, read.MaxTokens)
}

// An answer the exact grader cannot settle is ruled on by the model the agent
// chose for it, else the tutor's own, and asked as the agent set it.
func TestMasteryServiceGradeAsksTheModelsTheAgentChose(t *testing.T) {
	ruled := func(t *testing.T, models types.MasteryModels) *judgeFixture {
		t.Helper()
		f := newJudgeFixture(t)
		f.pose(masteryCarry)
		f.answer("because columns overflow")
		f.models.chat.replies = []string{masteryVerdictReply(
			`{"question_id":"q-carry","result":"partial","confidence":0.9,"feedback":"Half of it."}`)}
		outcome, err := f.service.Grade(f.ctx, 7, f.path().ID, mastery.ToolArgs{
			"question_id": "q-carry", "answer": "because columns overflow", "_session_id": "s1", "_turn_id": "t2",
		}, models)
		require.NoError(t, err)
		payloadOf(t, outcome, "mastery_grade")
		require.Len(t, f.models.chat.requests, 1)
		return f
	}
	// askedWith is how the one ruling was asked: its temperature and ceiling.
	askedWith := func(f *judgeFixture) (float64, int) {
		options := f.models.chat.requests[0].options
		return options.Temperature, options.MaxTokens
	}

	// The tutor's own model rules, as shipped.
	tutor := ruled(t, types.MasteryModels{Chat: "model-tutor"})
	require.Equal(t, "model-tutor", tutor.models.asked)
	require.Zero(t, tutor.models.listed)
	temperature, tokens := askedWith(tutor)
	require.InDelta(t, masteryJudgeTemperature, temperature, 1e-9)
	require.Equal(t, masteryJudgeTokens, tokens)

	// The agent's own model for the ruling, asked as it set.
	chosen := ruled(t, types.MasteryModels{Chat: "model-tutor", Settings: &types.MasteryConfig{
		JudgeModelID: "model-ruler", JudgeTemperature: masterySetting(0), JudgeMaxTokens: 4096,
	}})
	require.Equal(t, "model-ruler", chosen.models.asked)
	require.Zero(t, chosen.models.listed)
	temperature, tokens = askedWith(chosen)
	require.Zero(t, temperature, "a temperature set to zero is a setting")
	require.Equal(t, 4096, tokens)

	// A call made from no conversation takes the workspace's utility model.
	utility := ruled(t, types.MasteryModels{})
	require.Equal(t, 1, utility.models.listed)
	require.Equal(t, "model-judge", utility.models.asked)
}

// The agent's mastery settings reach the config a tutor's turn runs on.
func TestAgentConfigCarriesTheMasterySettings(t *testing.T) {
	svc := newTagTargetSessionService()
	settings := &types.MasteryConfig{OutlineModelID: "model-outline"}
	req := &types.QARequest{
		Session: &types.Session{ID: "session", TenantID: 100},
		// A provider of its own keeps the config off the web search provider
		// store, which this service does not carry.
		CustomAgent: &types.CustomAgent{Config: types.CustomAgentConfig{
			WebSearchProviderID: "provider", Mastery: settings,
		}},
	}

	cfg, err := svc.buildAgentConfig(tagTargetContext(), req, &types.Tenant{ID: 100}, 100)
	require.NoError(t, err)
	require.Equal(t, settings, cfg.Mastery)

	req.CustomAgent.Config.Mastery = nil
	cfg, err = svc.buildAgentConfig(tagTargetContext(), req, &types.Tenant{ID: 100}, 100)
	require.NoError(t, err)
	require.Nil(t, cfg.Mastery, "an agent that holds no mastery settings holds none")
}

// The turn's opening is asked of the models the run holds: the tutor's chat
// model, and whatever the agent set over it.
func TestOpenMasteryTurnHandsTheServiceTheAgentModels(t *testing.T) {
	settings := &types.MasteryConfig{JudgeModelID: "model-ruler"}
	opener := &fakeMasteryOpener{}
	config := tutorConfig(tools.ToolMasteryQuiz)
	config.Mastery = settings

	(&agentService{masteryService: opener}).openMasteryTurn(tagTargetContext(), &recordingEngine{}, config,
		"session-1", "msg-1", &fakeMasteryChat{}, event.NewEventBus())

	require.Equal(t, 1, opener.calls)
	require.Equal(t, types.MasteryModels{Chat: "model-judge", Settings: settings},
		types.MasteryModels{Chat: opener.model, Settings: opener.settings})

	// An agent that set nothing opens on its chat model alone.
	opener = &fakeMasteryOpener{}
	(&agentService{masteryService: opener}).openMasteryTurn(tagTargetContext(), &recordingEngine{},
		tutorConfig(tools.ToolMasteryQuiz), "session-1", "msg-1", &fakeMasteryChat{}, event.NewEventBus())
	require.Equal(t, 1, opener.calls)
	require.Equal(t, "model-judge", opener.model)
	require.Nil(t, opener.settings)
}

// fakeMasterySideCalls is the mastery service as far as a tool call that may
// ask a model goes: it records the models each one was handed.
type fakeMasterySideCalls struct {
	interfaces.MasteryService
	models map[string]types.MasteryModels
}

func (f *fakeMasterySideCalls) SessionPath(context.Context, uint64, string) (*types.MasteryPathSession, error) {
	return &types.MasteryPathSession{SessionID: "session-1", PathID: "path-1"}, nil
}

func (f *fakeMasterySideCalls) Grade(_ context.Context, _ uint64, _ string, _ mastery.ToolArgs,
	models types.MasteryModels,
) (*mastery.ToolOutcome, error) {
	f.models[tools.ToolMasteryGrade] = models
	return &mastery.ToolOutcome{Success: true, Content: "{}"}, nil
}

func (f *fakeMasterySideCalls) Assess(_ context.Context, _ uint64, _ string, _ mastery.ToolArgs,
	models types.MasteryModels,
) (*mastery.ToolOutcome, error) {
	f.models[tools.ToolMasteryAssess] = models
	return &mastery.ToolOutcome{Success: true, Content: "{}"}, nil
}

func (f *fakeMasterySideCalls) DesignPath(_ context.Context, _ uint64, _, _ string,
	request types.MasteryDesignRequest,
) (*types.MasteryPathDesign, error) {
	f.models[tools.ToolMasteryDesignPath] = request.Models
	return &types.MasteryPathDesign{MasteryPathView: &types.MasteryPathView{ID: "path-1"}}, nil
}

// The tutor's tools are built with the models the run holds, and hand them to
// every call of theirs that may ask a model.
func TestMasteryToolsRunWithTheAgentModels(t *testing.T) {
	calls := map[string]string{
		tools.ToolMasteryGrade:      `{"question_id":"q-carry","answer":"because columns overflow"}`,
		tools.ToolMasteryAssess:     `{"knowledge_point_id":"kp-con"}`,
		tools.ToolMasteryDesignPath: `{"goal":"Diagonalise a matrix"}`,
	}
	register := func(settings *types.MasteryConfig) *fakeMasterySideCalls {
		masterySvc := &fakeMasterySideCalls{models: map[string]types.MasteryModels{}}
		config := tutorConfig(tools.ToolMasteryGrade, tools.ToolMasteryAssess, tools.ToolMasteryDesignPath)
		config.Mastery = settings
		registry := tools.NewToolRegistry()
		require.NoError(t, (&agentService{masteryService: masterySvc}).registerTools(
			tagTargetContext(), registry, config, nil, &fakeMasteryChat{}, "session-1", nil))
		turn := tools.WithToolExecContext(tagTargetContext(), &tools.ToolExecContext{
			SessionID: "session-1", AssistantMessageID: "turn-1", UserQuery: "because columns overflow",
		})
		for name, args := range calls {
			tool, err := registry.GetTool(name)
			require.NoError(t, err, name)
			result, err := tool.Execute(turn, json.RawMessage(args))
			require.NoError(t, err, name)
			require.True(t, result.Success, name)
		}
		return masterySvc
	}

	settings := &types.MasteryConfig{OutlineModelID: "model-outline", JudgeModelID: "model-ruler"}
	served := register(settings)
	require.Len(t, served.models, len(calls))
	for name := range calls {
		require.Equal(t, types.MasteryModels{Chat: "model-judge", Settings: settings}, served.models[name], name)
	}

	// An agent that set nothing hands its chat model alone.
	served = register(nil)
	require.Equal(t, types.MasteryModels{Chat: "model-judge"}, served.models[tools.ToolMasteryDesignPath])
}

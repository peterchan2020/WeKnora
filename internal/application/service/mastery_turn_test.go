package service

// How a turn on a mastery path opens, from the request to the engine: the
// card the learner answered or declined reaches the agent config, and a run
// that can pose mastery questions opens with the path's status and the
// rulings the engine made on that card.

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// The card the learner answered or declined reaches the agent config as the
// engine takes it: trimmed, and absent when blank.
func TestAgentConfigCarriesTheMasteryCard(t *testing.T) {
	svc := newTagTargetSessionService()
	req := &types.QARequest{
		Session: &types.Session{ID: "session", TenantID: 100},
		// A provider of its own keeps the config off the web search provider
		// store, which this service does not carry.
		CustomAgent:   &types.CustomAgent{Config: types.CustomAgentConfig{WebSearchProviderID: "provider"}},
		MasteryAnswer: &types.MasteryCardAnswer{QuestionID: " q-sum ", Text: " 4 "},
		MasterySkip:   &types.MasteryCardSkip{QuestionID: " q-carry "},
	}
	cfg, err := svc.buildAgentConfig(tagTargetContext(), req, &types.Tenant{ID: 100}, 100)
	require.NoError(t, err)
	require.Equal(t, &types.MasteryCardAnswer{QuestionID: "q-sum", Text: "4"}, cfg.MasteryAnswer)
	require.Equal(t, &types.MasteryCardSkip{QuestionID: "q-carry"}, cfg.MasterySkip)

	req.MasteryAnswer = &types.MasteryCardAnswer{QuestionID: "q-sum", Text: "  "}
	req.MasterySkip = &types.MasteryCardSkip{QuestionID: " "}
	cfg, err = svc.buildAgentConfig(tagTargetContext(), req, &types.Tenant{ID: 100}, 100)
	require.NoError(t, err)
	require.Nil(t, cfg.MasteryAnswer, "a blank answer is no card answer")
	require.Nil(t, cfg.MasterySkip, "a skip naming no question is no skip")
}

// fakeMasteryOpener is the mastery service as far as a turn's opening goes:
// it records what the turn asked and answers with what the test says.
type fakeMasteryOpener struct {
	interfaces.MasteryService
	opening              *types.MasteryTurnOpening
	err                  error
	calls                int
	session, turn, model string
	answer               *types.MasteryCardAnswer
	skip                 *types.MasteryCardSkip
}

func (f *fakeMasteryOpener) OpenTurn(_ context.Context, _ uint64, sessionID, turnID string,
	answer *types.MasteryCardAnswer, skip *types.MasteryCardSkip, modelID string,
) (*types.MasteryTurnOpening, error) {
	f.calls++
	f.session, f.turn, f.model, f.answer, f.skip = sessionID, turnID, modelID, answer, skip
	return f.opening, f.err
}

// recordingEngine keeps what the service handed the engine.
type recordingEngine struct {
	interfaces.AgentEngine
	turn *types.MasteryTurnOpening
}

func (e *recordingEngine) SetMasteryTurn(turn *types.MasteryTurnOpening) { e.turn = turn }

func tutorConfig(allowed ...string) *types.AgentConfig {
	return &types.AgentConfig{AllowedTools: allowed}
}

func TestOpenMasteryTurnHandsTheEngineTheOpening(t *testing.T) {
	opening := &types.MasteryTurnOpening{Snapshot: "[Current-turn mastery_status snapshot]\n{}"}
	opener := &fakeMasteryOpener{opening: opening}
	svc := &agentService{masteryService: opener}
	engine := &recordingEngine{}
	card := &types.MasteryCardAnswer{QuestionID: "q-sum", Text: "4"}
	config := tutorConfig(tools.ToolMasteryQuiz, tools.ToolSearchKnowledge)
	config.MasteryAnswer = card

	svc.openMasteryTurn(tagTargetContext(), engine, config, "session-1", "msg-1", &fakeMasteryChat{})

	require.Equal(t, 1, opener.calls)
	require.Equal(t, "session-1", opener.session)
	require.Equal(t, "msg-1", opener.turn, "a turn is the assistant message it writes")
	require.Equal(t, card, opener.answer)
	require.Nil(t, opener.skip)
	// The tutor's own model judges what the stored key cannot settle.
	require.Equal(t, "model-judge", opener.model)
	require.Same(t, opening, engine.turn)
}

func TestOpenMasteryTurnHandsTheEngineNothingItShouldNot(t *testing.T) {
	opening := &types.MasteryTurnOpening{Snapshot: "status"}
	engine := &recordingEngine{}

	// An agent that cannot pose mastery questions is no tutor, however its
	// session is bound.
	opener := &fakeMasteryOpener{opening: opening}
	svc := &agentService{masteryService: opener}
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolSearchKnowledge), "s", "m", nil)
	require.Zero(t, opener.calls)
	require.Nil(t, engine.turn)

	// Nor is a turn outside a tenant: the path is the tenant's to find.
	svc.openMasteryTurn(context.Background(), engine, tutorConfig(tools.ToolMasteryQuiz), "s", "m", nil)
	require.Zero(t, opener.calls)

	// A session on no path opens with nothing: nil is not handed over.
	opener = &fakeMasteryOpener{opening: nil}
	svc.masteryService = opener
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz), "s", "m", nil)
	require.Equal(t, 1, opener.calls)
	require.Nil(t, engine.turn)

	// A path that cannot be read never sinks the turn: the tutor's own tools
	// report what the path refuses.
	opener = &fakeMasteryOpener{err: errors.New("the store is down")}
	svc.masteryService = opener
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz), "s", "m", nil)
	require.Equal(t, 1, opener.calls)
	require.Nil(t, engine.turn)

	// No mastery service at all, as in a build without the tutor.
	svc.masteryService = nil
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz), "s", "m", nil)
	require.Nil(t, engine.turn)
}

// The default tool set does not pose mastery questions: only a tutor's does.
func TestMasteryToolsAllowedFollowsTheWhitelist(t *testing.T) {
	require.False(t, masteryToolsAllowed(tutorConfig()))
	require.False(t, masteryToolsAllowed(tutorConfig(tools.ToolMasteryGrade)))
	require.True(t, masteryToolsAllowed(tutorConfig(tools.ToolMasteryStatus, tools.ToolMasteryQuiz)))
	require.False(t, masteryToolsAllowed(nil))
}

// The tutor's tools are registered where the agent's allowlist names them,
// and only where there is a mastery service to run them.
func TestMasteryToolsFollowTheAllowlist(t *testing.T) {
	all := []string{
		tools.ToolMasteryStatus, tools.ToolMasteryQuiz, tools.ToolMasteryGrade,
		tools.ToolMasteryAssess, tools.ToolMasterySkipQuestion, tools.ToolMasteryDeferObjective,
	}
	register := func(mastery interfaces.MasteryService, allowed ...string) *tools.ToolRegistry {
		registry := tools.NewToolRegistry()
		svc := &agentService{masteryService: mastery}
		require.NoError(t, svc.registerTools(tagTargetContext(), registry,
			&types.AgentConfig{AllowedTools: allowed}, nil, &fakeMasteryChat{}, "session-1", nil))
		return registry
	}

	registry := register(&fakeMasteryOpener{}, all...)
	require.ElementsMatch(t, all, registry.ListTools())
	for _, name := range all {
		tool, err := registry.GetTool(name)
		require.NoError(t, err, name)
		require.Equal(t, name, tool.Name())
	}

	// An agent that names the status alone gets the status alone: the default
	// tool set never poses a mastery question.
	registry = register(&fakeMasteryOpener{}, tools.ToolMasteryStatus, tools.ToolThinking)
	require.ElementsMatch(t, []string{tools.ToolMasteryStatus, tools.ToolThinking}, registry.ListTools())

	// Without the mastery service none are registered, and nothing fails.
	registry = register(nil, all...)
	require.Empty(t, registry.ListTools())
}

var _ chat.Chat = (*fakeMasteryChat)(nil)

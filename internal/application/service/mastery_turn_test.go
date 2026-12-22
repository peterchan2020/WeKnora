package service

// How a turn on a mastery path opens, from the request to the engine: the
// card the learner answered or declined, and what they asked of a route's
// card, reach the agent config, and a run that can pose mastery questions or
// design a route opens with the path's status and the rulings the engine made.

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// The card the learner answered or declined reaches the agent config as the
// engine takes it: trimmed, and absent when blank. So does what they asked of
// a route's card.
func TestAgentConfigCarriesTheMasteryCard(t *testing.T) {
	svc := newTagTargetSessionService()
	req := &types.QARequest{
		Session: &types.Session{ID: "session", TenantID: 100},
		// A provider of its own keeps the config off the web search provider
		// store, which this service does not carry.
		CustomAgent:       &types.CustomAgent{Config: types.CustomAgentConfig{WebSearchProviderID: "provider"}},
		MasteryAnswer:     &types.MasteryCardAnswer{QuestionID: " q-sum ", Text: " 4 "},
		MasterySkip:       &types.MasteryCardSkip{QuestionID: " q-carry "},
		MasteryPathAction: &types.MasteryPathAction{Action: " start ", PathID: " path-1 "},
	}
	cfg, err := svc.buildAgentConfig(tagTargetContext(), req, &types.Tenant{ID: 100}, 100)
	require.NoError(t, err)
	require.Equal(t, &types.MasteryCardAnswer{QuestionID: "q-sum", Text: "4"}, cfg.MasteryAnswer)
	require.Equal(t, &types.MasteryCardSkip{QuestionID: "q-carry"}, cfg.MasterySkip)
	require.Equal(t, &types.MasteryPathAction{Action: "start", PathID: "path-1"}, cfg.MasteryPathAction)
	// A turn that bound nothing offers a route nothing.
	require.Nil(t, cfg.MasteryMaterials)

	req.MasteryAnswer = &types.MasteryCardAnswer{QuestionID: "q-sum", Text: "  "}
	req.MasterySkip = &types.MasteryCardSkip{QuestionID: " "}
	req.MasteryPathAction = &types.MasteryPathAction{Action: "no-such-action"}
	req.MasteryMaterials = &types.MasteryMaterials{
		KnowledgeBaseIDs: []string{"kb-other"},
		Attachments:      []types.MasteryText{{Name: "notes.pdf", Content: "Eigenvalues"}},
	}
	cfg, err = svc.buildAgentConfig(tagTargetContext(), req, &types.Tenant{ID: 100}, 100)
	require.NoError(t, err)
	require.Nil(t, cfg.MasteryAnswer, "a blank answer is no card answer")
	require.Nil(t, cfg.MasterySkip, "a skip naming no question is no skip")
	require.Nil(t, cfg.MasteryPathAction, "an action the engine does not know is no action")
	// The route is designed off what the turn resolved to, not off a list of
	// its own: the knowledge bases follow the scope, the uploads ride along.
	require.Equal(t, &types.MasteryMaterials{
		KnowledgeBaseIDs: cfg.KnowledgeBases, KnowledgeIDs: cfg.KnowledgeIDs,
		Attachments: []types.MasteryText{{Name: "notes.pdf", Content: "Eigenvalues"}},
	}, cfg.MasteryMaterials)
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
	action               *types.MasteryPathAction
	// settings is what the turn carried for its side calls beside the model.
	settings *types.MasteryConfig
}

func (f *fakeMasteryOpener) OpenTurn(_ context.Context, _ uint64, sessionID, turnID string,
	answer *types.MasteryCardAnswer, skip *types.MasteryCardSkip, models types.MasteryModels,
	action *types.MasteryPathAction,
) (*types.MasteryTurnOpening, error) {
	f.calls++
	f.session, f.turn, f.model = sessionID, turnID, models.Chat
	f.answer, f.skip, f.action, f.settings = answer, skip, action, models.Settings
	return f.opening, f.err
}

// recordingEngine keeps what the service handed the engine.
type recordingEngine struct {
	interfaces.AgentEngine
	turn         *types.MasteryTurnOpening
	closing      types.MasteryClosing
	lesson       types.MasteryLesson
	quoteReader  types.MasteryQuoteReader
	answerReader types.MasteryAnswerReader
}

func (e *recordingEngine) SetMasteryTurn(turn *types.MasteryTurnOpening) { e.turn = turn }

func (e *recordingEngine) SetMasteryClosing(closing types.MasteryClosing) { e.closing = closing }

func (e *recordingEngine) SetMasteryLesson(lesson types.MasteryLesson) { e.lesson = lesson }

func (e *recordingEngine) SetMasteryQuoteReader(reader types.MasteryQuoteReader) {
	e.quoteReader = reader
}

func (e *recordingEngine) SetMasteryAnswerReader(reader types.MasteryAnswerReader) {
	e.answerReader = reader
}

// fakeMasteryCloser is the mastery service as far as a turn's closing goes.
type fakeMasteryCloser struct {
	*fakeMasteryOpener
	calls       int
	openedWhole bool
	session     string
	turn        string
}

func (f *fakeMasteryCloser) CloseTurn(_ context.Context, _ uint64, sessionID, turnID string,
	openedWhole bool,
) (*types.AgentStep, error) {
	f.calls++
	f.openedWhole, f.session, f.turn = openedWhole, sessionID, turnID
	return nil, nil
}

// The engine is told how the turn closes: the mastery service reads the
// route's status for this session and turn once the tutor is done, told by
// the engine whether the route was whole as the turn opened. A turn whose
// route could not be read when it opened is given no closing: nothing was
// read then, so nothing is compared now.
func TestOpenMasteryTurnHandsTheEngineTheClosing(t *testing.T) {
	opening := &types.MasteryTurnOpening{Snapshot: "status", Complete: true}
	closer := &fakeMasteryCloser{fakeMasteryOpener: &fakeMasteryOpener{opening: opening}}
	svc := &agentService{masteryService: closer}
	engine := &recordingEngine{}

	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz),
		"session-1", "msg-1", nil, event.NewEventBus())

	require.Same(t, opening, engine.turn)
	require.NotNil(t, engine.closing)
	_, err := engine.closing(tagTargetContext(), true)
	require.NoError(t, err)
	require.Equal(t, 1, closer.calls)
	require.Equal(t, "session-1", closer.session)
	require.Equal(t, "msg-1", closer.turn)
	require.True(t, closer.openedWhole, "what the turn opened on is the engine's to say")

	// A chat on no path has a closing too: a route may come to be in the turn.
	closer.opening = nil
	engine = &recordingEngine{}
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz),
		"session-1", "msg-2", nil, event.NewEventBus())
	require.Nil(t, engine.turn)
	require.NotNil(t, engine.closing)

	svc.masteryService = &fakeMasteryCloser{
		fakeMasteryOpener: &fakeMasteryOpener{err: errors.New("the store is down")},
	}
	engine = &recordingEngine{}
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz),
		"session-1", "msg-3", nil, event.NewEventBus())
	require.NotNil(t, engine.turn)
	require.Equal(t, mastery.StatusUnavailableNotice, engine.turn.Unavailable)
	require.Nil(t, engine.closing, "a turn that read no route when it opened closes on none")
}

// fakeMasteryAnswerReader is the mastery service as far as the answers a
// route holds back go: it records which session's were asked for.
type fakeMasteryAnswerReader struct {
	*fakeMasteryOpener
	calls   int
	session string
}

func (f *fakeMasteryAnswerReader) UnearnedAnswers(_ context.Context, _ uint64, sessionID string,
) ([]string, error) {
	f.calls++
	f.session = sessionID
	return []string{"18 cans"}, nil
}

// The engine is told how the turn reads the answers of the route it designs:
// a turn that opens on no route may design one whose problem's answer the
// learner has yet to earn, and the engine reads the turn's words against it
// once the route is on the card. Every turn that can open a mastery turn is
// told, on a path or not — the route may be designed from either.
func TestOpenMasteryTurnHandsTheEngineTheAnswerReader(t *testing.T) {
	reader := &fakeMasteryAnswerReader{fakeMasteryOpener: &fakeMasteryOpener{}}
	svc := &agentService{masteryService: reader}
	engine := &recordingEngine{}

	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz),
		"session-1", "msg-1", nil, event.NewEventBus())

	require.NotNil(t, engine.answerReader, "the turn can read the answers of a route it designs")
	answers, err := engine.answerReader(tagTargetContext())
	require.NoError(t, err)
	require.Equal(t, []string{"18 cans"}, answers)
	require.Equal(t, "session-1", reader.session, "read for the turn's own session")
	require.Equal(t, 1, reader.calls)

	// A turn whose route cannot be read is handed the notice instead, and can
	// still design a route in the conversation.
	reader = &fakeMasteryAnswerReader{fakeMasteryOpener: &fakeMasteryOpener{
		err: errors.New("the store is down"),
	}}
	svc.masteryService = reader
	engine = &recordingEngine{}
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz),
		"session-2", "msg-2", nil, event.NewEventBus())
	require.NotNil(t, engine.turn)
	require.NotNil(t, engine.answerReader)
}

// fakeMasteryLessonRecorder is the mastery service as far as a turn's lesson
// goes: it records what the turn reported.
type fakeMasteryLessonRecorder struct {
	*fakeMasteryOpener
	calls                                int
	reply, asked, learner, session, turn string
}

func (f *fakeMasteryLessonRecorder) RecordLessons(_ context.Context, _ uint64, reply, asked, learner, sessionID,
	turnID string, _ types.MasteryModels,
) error {
	f.calls++
	f.reply, f.asked, f.learner, f.session, f.turn = reply, asked, learner, sessionID, turnID
	return nil
}

// The engine is told how the turn reports its lesson: the mastery service
// records what the reply taught, with the objective the learner asked to be
// taught when there is one — with the session and the turn it was. A turn
// that read no route when it opened reports nothing.
func TestOpenMasteryTurnHandsTheEngineTheLesson(t *testing.T) {
	recorder := &fakeMasteryLessonRecorder{fakeMasteryOpener: &fakeMasteryOpener{
		opening: &types.MasteryTurnOpening{Snapshot: "status", TeachOnly: "kp-overview"},
	}}
	svc := &agentService{masteryService: recorder}
	engine := &recordingEngine{}

	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz),
		"session-1", "msg-1", nil, event.NewEventBus())
	require.NotNil(t, engine.lesson)
	require.Zero(t, recorder.calls, "nothing is recorded before the tutor is asked")

	require.NoError(t, engine.lesson(tagTargetContext(), "这一项只需了解：全书分成五个部分。", "kp-overview", "继续"))
	require.Equal(t, 1, recorder.calls)
	require.Equal(t, "这一项只需了解：全书分成五个部分。", recorder.reply)
	require.Equal(t, "kp-overview", recorder.asked)
	require.Equal(t, "继续", recorder.learner)
	require.Equal(t, "session-1", recorder.session)
	require.Equal(t, "msg-1", recorder.turn, "a turn is the assistant message it writes")

	// A turn on no path has no lesson to report: whatever the engine says of
	// it reaches nothing. A turn whose route could not be read is handed no
	// way to report at all — nothing was read, so nothing is recorded.
	unbound := &fakeMasteryLessonRecorder{fakeMasteryOpener: &fakeMasteryOpener{opening: nil}}
	svc.masteryService = unbound
	engine = &recordingEngine{}
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz),
		"session-1", "msg-2", nil, event.NewEventBus())
	require.NotNil(t, engine.lesson)
	require.NoError(t, engine.lesson(tagTargetContext(), "这一项只需了解：全书分成五个部分。", "", "看一下学习进度"))
	require.Zero(t, unbound.calls)

	unread := &fakeMasteryLessonRecorder{fakeMasteryOpener: &fakeMasteryOpener{err: errors.New("the store is down")}}
	svc.masteryService = unread
	engine = &recordingEngine{}
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz),
		"session-1", "msg-3", nil, event.NewEventBus())
	require.Nil(t, engine.lesson)
	require.Zero(t, unread.calls)
}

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

	svc.openMasteryTurn(tagTargetContext(), engine, config, "session-1", "msg-1", &fakeMasteryChat{},
		event.NewEventBus())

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
	bus := event.NewEventBus()

	// An agent that can neither pose mastery questions nor design a route is no
	// tutor, however its session is bound.
	opener := &fakeMasteryOpener{opening: opening}
	svc := &agentService{masteryService: opener}
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolSearchKnowledge), "s", "m", nil, bus)
	require.Zero(t, opener.calls)
	require.Nil(t, engine.turn)

	// Nor is a turn outside a tenant: the path is the tenant's to find.
	svc.openMasteryTurn(context.Background(), engine, tutorConfig(tools.ToolMasteryQuiz), "s", "m", nil, bus)
	require.Zero(t, opener.calls)

	// A session on no path opens with nothing: nil is not handed over.
	opener = &fakeMasteryOpener{opening: nil}
	svc.masteryService = opener
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz), "s", "m", nil, bus)
	require.Equal(t, 1, opener.calls)
	require.Nil(t, engine.turn)

	// A path that cannot be read never sinks the turn, as it does not
	// upstream — and is not mistaken for no path either: no block at all is
	// what has the tutor design a route over the path being studied.
	opener = &fakeMasteryOpener{err: errors.New("the store is down")}
	svc.masteryService = opener
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz), "s", "m", nil, bus)
	require.Equal(t, 1, opener.calls)
	require.NotNil(t, engine.turn, "the tutor is told the status is unknown")
	require.Equal(t, mastery.StatusUnavailableNotice, engine.turn.Unavailable)
	require.Empty(t, engine.turn.Snapshot, "nothing is kept of a status that was never read")
	require.Empty(t, engine.turn.Seed)
	require.Empty(t, engine.turn.Steps)

	// No mastery service at all, as in a build without the tutor.
	svc.masteryService = nil
	engine = &recordingEngine{}
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz), "s", "m", nil, bus)
	require.Nil(t, engine.turn)
}

// The engine is told where a reply's quotes are read back from on every kind
// of turn: a reply quotes the material whether or not the turn opened on a
// path, and whatever the path's service is.
func TestOpenMasteryTurnAlwaysHandsTheEngineTheQuoteReader(t *testing.T) {
	svc := &agentService{}
	for name, config := range map[string]*types.AgentConfig{
		"tutor":                 tutorConfig(tools.ToolMasteryQuiz),
		"an agent but no tutor": tutorConfig(tools.ToolSearchKnowledge),
	} {
		svc.masteryService = &fakeMasteryOpener{}
		engine := &recordingEngine{}
		svc.openMasteryTurn(tagTargetContext(), engine, config, "s", "m", nil, event.NewEventBus())
		require.NotNil(t, engine.quoteReader, name)
	}

	// No mastery service at all, as in a build without the tutor.
	svc.masteryService = nil
	engine := &recordingEngine{}
	svc.openMasteryTurn(tagTargetContext(), engine, tutorConfig(tools.ToolMasteryQuiz), "s", "m", nil, event.NewEventBus())
	require.NotNil(t, engine.quoteReader)
}

// What the learner asked of a route's card reaches the engine before anything
// else in the turn, and a route designed again is seen being designed: it is
// done before the engine runs, under the call its result arrives on.
func TestOpenMasteryTurnDoesWhatTheRouteCardAsked(t *testing.T) {
	var calls []event.AgentToolCallData
	bus := event.NewEventBus()
	bus.On(event.EventAgentToolCall, func(_ context.Context, evt event.Event) error {
		calls = append(calls, evt.Data.(event.AgentToolCallData))
		return nil
	})
	start := &types.MasteryPathAction{Action: types.MasteryPathActionStart, PathID: "path-1"}
	opener := &fakeMasteryOpener{}
	svc := &agentService{masteryService: opener}

	// A run that can only design routes still opens with what the card asked.
	svc.openMasteryTurn(tagTargetContext(), &recordingEngine{},
		tutorConfig(tools.ToolMasteryDesignPath), "session-1", "msg-1", nil, bus)
	require.Equal(t, 1, opener.calls)
	require.Nil(t, opener.action, "a turn that asked nothing of a card asks nothing")

	config := tutorConfig(tools.ToolMasteryDesignPath)
	config.MasteryPathAction = start
	svc.openMasteryTurn(tagTargetContext(), &recordingEngine{}, config, "session-1", "msg-2", nil, bus)
	require.Equal(t, 2, opener.calls)
	require.Equal(t, start, opener.action)
	// Starting a route is quick: nothing is shown being done.
	require.Empty(t, calls)

	config.MasteryPathAction = &types.MasteryPathAction{
		Action: types.MasteryPathActionRedesign, PathID: "path-1",
	}
	svc.openMasteryTurn(tagTargetContext(), &recordingEngine{}, config, "session-1", "msg-3", nil, bus)
	require.Equal(t, 1, len(calls))
	require.Equal(t, masteryRouteCallID("msg-3"), calls[0].ToolCallID)
	require.Equal(t, tools.ToolMasteryDesignPath, calls[0].ToolName)
	require.Equal(t, map[string]any{"action": "redesign", "restart": true, "path_id": "path-1"},
		calls[0].Arguments)

	// Covering the files a route left out is a design too, shown the same way.
	cover := &types.MasteryPathAction{
		Action: types.MasteryPathActionCover, PathID: "path-1", Documents: []string{"Lecture 2", "Lecture 3"},
	}
	config.MasteryPathAction = cover
	svc.openMasteryTurn(tagTargetContext(), &recordingEngine{}, config, "session-1", "msg-4", nil, bus)
	require.Equal(t, 4, opener.calls)
	require.Equal(t, cover, opener.action)
	require.Len(t, calls, 2)
	require.Equal(t, map[string]any{
		"action": "cover", "must_cover": []string{"Lecture 2", "Lecture 3"}, "path_id": "path-1",
	}, calls[1].Arguments)
}

// The default tool set does not pose mastery questions: only a tutor's does.
func TestMasteryToolsAllowedFollowsTheWhitelist(t *testing.T) {
	require.False(t, masteryToolsAllowed(tutorConfig()))
	require.False(t, masteryToolsAllowed(tutorConfig(tools.ToolMasteryGrade)))
	require.True(t, masteryToolsAllowed(tutorConfig(tools.ToolMasteryStatus, tools.ToolMasteryQuiz)))
	require.False(t, masteryToolsAllowed(nil))
	require.True(t, masteryDesignAllowed(tutorConfig(tools.ToolMasteryDesignPath)))
	require.False(t, masteryDesignAllowed(tutorConfig(tools.ToolMasteryQuiz)))
}

// Every tool of the tutor but the one that reads changes the path, so a run
// that mounts any of them holds the path for its turn.
func TestMasteryReachesAPathNamesEveryToolButTheReader(t *testing.T) {
	require.False(t, masteryReachesAPath(tutorConfig()))
	require.False(t, masteryReachesAPath(tutorConfig(tools.ToolMasteryStatus, tools.ToolSearchKnowledge)))
	require.True(t, masteryReachesAPath(tutorConfig(tools.ToolMasteryStatus, tools.ToolMasteryGrade)))
	for _, name := range []string{
		tools.ToolMasteryDesignPath, tools.ToolMasteryConfirmPath, tools.ToolMasteryQuiz,
		tools.ToolMasteryGrade, tools.ToolMasteryAssess, tools.ToolMasterySkipQuestion,
		tools.ToolMasteryDeferObjective,
	} {
		require.True(t, masteryReachesAPath(tutorConfig(name)), name)
	}
	require.False(t, masteryReachesAPath(nil))
}

// fakeMasteryHolder is the mastery service as far as a turn's lease goes: it
// records what the turn asked and answers with what the test says.
type fakeMasteryHolder struct {
	interfaces.MasteryService
	calls         int
	release       func()
	err           error
	session, turn string
}

func (f *fakeMasteryHolder) HoldTurnPath(_ context.Context, _ uint64, sessionID, turnID string) (func(), error) {
	f.calls++
	f.session, f.turn = sessionID, turnID
	return f.release, f.err
}

// A turn holds the path before anything of it touches the path — a refusal
// there is the turn's answer — and a run that can only read, or is outside a
// tenant, or has no mastery service, asks for nothing.
func TestHoldMasteryPathFollowsTheToolsAndTheTenant(t *testing.T) {
	refused := &MasteryPathBusyError{PathID: "path-1", Holder: "session-a"}
	holder := &fakeMasteryHolder{err: refused}
	svc := &sessionService{masteryService: holder}

	_, err := svc.holdMasteryPath(tagTargetContext(),
		tutorConfig(tools.ToolMasteryQuiz, tools.ToolSearchKnowledge), "session-1", "msg-1")
	require.ErrorIs(t, err, refused, "a path held elsewhere refuses the turn")
	require.Equal(t, 1, holder.calls)
	require.Equal(t, "session-1", holder.session)
	require.Equal(t, "msg-1", holder.turn, "a turn is the assistant message it writes")

	for _, config := range []*types.AgentConfig{
		tutorConfig(tools.ToolMasteryStatus),
		tutorConfig(tools.ToolMasteryStatus, tools.ToolSearchKnowledge),
		tutorConfig(tools.ToolSearchKnowledge),
		nil,
	} {
		release, err := svc.holdMasteryPath(tagTargetContext(), config, "session-1", "msg-1")
		require.NoError(t, err)
		require.Nil(t, release, "a run that changes nothing on a path holds nothing")
	}
	_, err = svc.holdMasteryPath(context.Background(), tutorConfig(tools.ToolMasteryQuiz), "s", "m")
	require.NoError(t, err)
	require.Equal(t, 1, holder.calls, "a turn outside a tenant: the path is the tenant's to find")

	svc.masteryService = nil
	release, err := svc.holdMasteryPath(tagTargetContext(), tutorConfig(tools.ToolMasteryQuiz), "s", "m")
	require.NoError(t, err)
	require.Nil(t, release)
}

// The tutor's tools are registered where the agent's allowlist names them,
// and only where there is a mastery service to run them.
func TestMasteryToolsFollowTheAllowlist(t *testing.T) {
	all := []string{
		tools.ToolMasteryDesignPath, tools.ToolMasteryConfirmPath,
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

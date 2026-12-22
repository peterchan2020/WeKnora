package service

// How a turn on a mastery path opens: the agent service hands the engine the
// path's status and the rulings the mastery service made on the learner's
// card, before the tutor is asked anything.

import (
	"context"
	"slices"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// openMasteryTurn gives the engine what a turn on a mastery path opens with.
// Only a run that can pose mastery questions or design a route opens with one;
// on a session bound to no path there is nothing to open with, unless the
// learner acted on a route's card.
func (s *agentService) openMasteryTurn(ctx context.Context, engine interfaces.AgentEngine,
	config *types.AgentConfig, sessionID, messageID string, chatModel chat.Chat, eventBus *event.EventBus,
) {
	// Where the reply's quotes are read back from when no tool of the turn
	// returned them — set whatever becomes of the turn, as a reply quotes the
	// material on every kind of turn.
	engine.SetMasteryQuoteReader(s.masteryQuoteReader())
	if s.masteryService == nil || (!masteryToolsAllowed(config) && !masteryDesignAllowed(config)) {
		return
	}
	tenantID, ok := types.TenantIDFromContext(ctx)
	if !ok {
		return
	}
	// Designing a route takes as long as the model does, and it is done before
	// the engine runs: the learner sees it being made, under the call the
	// engine's result will arrive on. Covering the files a route left out is a
	// design too, and so is going on from where it ends.
	if action := config.MasteryPathAction; action != nil &&
		(action.Action == types.MasteryPathActionRedesign || action.Action == types.MasteryPathActionCover ||
			action.Action == types.MasteryPathActionContinue) {
		args := map[string]any{"action": action.Action}
		switch action.Action {
		case types.MasteryPathActionRedesign:
			args["restart"] = true
		case types.MasteryPathActionCover:
			args["must_cover"] = action.Documents
		case types.MasteryPathActionContinue:
			args["continue_route"] = true
		}
		if action.PathID != "" {
			args["path_id"] = action.PathID
		}
		callID := masteryRouteCallID(messageID)
		_ = eventBus.Emit(ctx, event.Event{
			ID:        callID + "-designing",
			Type:      event.EventAgentToolCall,
			SessionID: sessionID,
			Data: event.AgentToolCallData{
				ToolCallID: callID,
				ToolName:   tools.ToolMasteryDesignPath,
				Arguments:  tools.SanitizeToolCallArgsForClient(tools.ToolMasteryDesignPath, args),
			},
		})
	}
	// A route designed in this turn was not there to be read as the turn
	// opened: its answers are read once it is on the learner's card — on a
	// turn that opened on a path, on one that opened on none, and on one whose
	// path could not be read, which may still design a route over it.
	engine.SetMasteryAnswerReader(func(ctx context.Context) ([]string, error) {
		return s.masteryService.UnearnedAnswers(ctx, tenantID, sessionID)
	})
	// The tutor's own model judges what the stored key cannot settle, and
	// designs a route — unless the agent chose another for either.
	opening, err := s.masteryService.OpenTurn(ctx, tenantID, sessionID, messageID,
		config.MasteryAnswer, config.MasterySkip, masteryModelsOf(config, chatModel, nil), config.MasteryPathAction)
	if err != nil {
		// A path that cannot be read never sinks the turn, as it does not
		// upstream: the loop goes on without a snapshot and the tutor falls
		// back to the status tool. Here no block at all is what tells the
		// tutor a conversation is on no path — and to design one, over the
		// path being studied — so the turn opens on a block that says the
		// status is unknown instead.
		logger.Warnf(ctx, "[Mastery] turn opening failed, session %s: %v", sessionID, err)
		engine.SetMasteryTurn(&types.MasteryTurnOpening{Unavailable: mastery.StatusUnavailableNotice})
		return
	}
	if opening != nil {
		engine.SetMasteryTurn(opening)
	}
	// An objective that only asks to be taught is recorded by the turn's own
	// lesson; nothing the tutor calls says it was given.
	models := masteryModelsOf(config, chatModel, nil)
	engine.SetMasteryLesson(func(ctx context.Context, reply, asked, learner string) error {
		if opening == nil {
			return nil
		}
		return s.masteryService.RecordLessons(ctx, tenantID, reply, asked, learner, sessionID, messageID, models)
	})
	// The turn that leaves the route whole, or no longer whole, says so
	// itself once the tutor is done: the tutor is not asked, and nothing else
	// would tell the conversation where the turn left the route. Only a turn
	// that read the route when it opened knows what it stood at then.
	engine.SetMasteryClosing(func(ctx context.Context, openedWhole bool) (*types.AgentStep, error) {
		return s.masteryService.CloseTurn(ctx, tenantID, sessionID, messageID, openedWhole)
	})
}

// masteryToolsAllowed reports a run that can pose and grade mastery questions.
func masteryToolsAllowed(config *types.AgentConfig) bool {
	return config != nil &&
		slices.Contains(tools.EffectiveAllowedTools(config.AllowedTools), tools.ToolMasteryQuiz)
}

// masteryDesignAllowed reports a run that can design a route in the
// conversation.
func masteryDesignAllowed(config *types.AgentConfig) bool {
	return config != nil && slices.Contains(
		tools.EffectiveAllowedTools(config.AllowedTools), tools.ToolMasteryDesignPath)
}

// masteryReachesAPath reports a run that can change a mastery path: any of
// the tutor's tools but the one that only reads it.
func masteryReachesAPath(config *types.AgentConfig) bool {
	if config == nil {
		return false
	}
	for _, name := range tools.EffectiveAllowedTools(config.AllowedTools) {
		if name != tools.ToolMasteryStatus && tools.IsMasteryTool(name) {
			return true
		}
	}
	return false
}

// holdMasteryPath takes the turn's lease on the mastery path its session is
// bound to, for a run that can change a path at all; a second conversation's
// turn on the same path is refused. See MasteryService.HoldTurnPath. What
// releases it is the caller's to call when the turn ends.
func (s *sessionService) holdMasteryPath(ctx context.Context, config *types.AgentConfig,
	sessionID, turnID string,
) (func(), error) {
	if s.masteryService == nil || !masteryReachesAPath(config) {
		return nil, nil
	}
	tenantID, ok := types.TenantIDFromContext(ctx)
	if !ok {
		return nil, nil
	}
	return s.masteryService.HoldTurnPath(ctx, tenantID, sessionID, turnID)
}

// chatModelID is the model tutoring the turn. Empty is a run without a chat
// model of its own, whose side calls take the workspace's utility model.
func chatModelID(model chat.Chat) string {
	if model == nil {
		return ""
	}
	return model.GetModelID()
}

// masteryModelsOf is how a run's mastery side calls reach a model: the agent's
// settings over the tutor's own model. search is the run's web search, where it
// is on, for the syllabus of a route's goal to be looked up by; nil where it is
// off.
func masteryModelsOf(config *types.AgentConfig, model chat.Chat, search types.MasterySearch) types.MasteryModels {
	models := types.MasteryModels{Chat: chatModelID(model), Search: search}
	if config != nil {
		models.Settings = config.Mastery
	}
	return models
}

// masterySearchOf is the run's web search as a mastery design looks a syllabus
// up by: nil where the search is off or its provider is unavailable, and
// nothing is looked up.
func masterySearchOf(client interfaces.WebClient) types.MasterySearch {
	if client == nil {
		return nil
	}
	return func(ctx context.Context, query string, max int) ([]*types.WebSearchResult, error) {
		return client.Search(ctx, types.WebSearchRequest{Query: query, MaxResults: max})
	}
}

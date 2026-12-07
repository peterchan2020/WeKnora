package service

// How a turn on a mastery path opens: the agent service hands the engine the
// path's status and the rulings the mastery service made on the learner's
// card, before the tutor is asked anything.

import (
	"context"
	"slices"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// openMasteryTurn gives the engine what a turn on a mastery path opens with.
// Only a run that can pose and grade mastery questions opens with a path's
// status; on a session bound to no path there is nothing to open with.
func (s *agentService) openMasteryTurn(ctx context.Context, engine interfaces.AgentEngine,
	config *types.AgentConfig, sessionID, messageID string, chatModel chat.Chat,
) {
	if s.masteryService == nil || !masteryToolsAllowed(config) {
		return
	}
	tenantID, ok := types.TenantIDFromContext(ctx)
	if !ok {
		return
	}
	// The tutor's own model judges what the stored key cannot settle.
	modelID := chatModelID(chatModel)
	opening, err := s.masteryService.OpenTurn(ctx, tenantID, sessionID, messageID,
		config.MasteryAnswer, config.MasterySkip, modelID)
	if err != nil {
		// A turn never sinks for its opening: the tutor's own tools report
		// what the path refuses.
		logger.Warnf(ctx, "[Mastery] turn opening failed, session %s: %v", sessionID, err)
		return
	}
	if opening != nil {
		engine.SetMasteryTurn(opening)
	}
}

// masteryToolsAllowed reports a run that can pose and grade mastery questions.
func masteryToolsAllowed(config *types.AgentConfig) bool {
	return config != nil &&
		slices.Contains(tools.EffectiveAllowedTools(config.AllowedTools), tools.ToolMasteryQuiz)
}

// chatModelID is the model that judges what a stored key cannot settle: the
// tutor's own. Empty is the workspace's utility model.
func chatModelID(model chat.Chat) string {
	if model == nil {
		return ""
	}
	return model.GetModelID()
}

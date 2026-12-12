package agent

// A route is designed when the learner asks for it, not when the tutor reads
// an earlier wish of theirs into the route they just confirmed.
//
// The tutor's prompt asks for that; a model that weighs the route against the
// conversation over the learner does not. A learner who pressed "start" on a
// route got it confirmed by the engine as the turn opened, and then designed
// again by the tutor in the same turn — it had noticed the route's first
// objective did not suit something they said before, and set about replacing
// the route they had just agreed to. So the turn holds the call back when the
// message it answers was a card's: the tutor is told by the refusal, and goes
// on teaching the route that stands.

import (
	"strings"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// designUnaskedRefusal is the result of a mastery_design_path call the turn
// puts back. nil when the call goes on: not a design, or a turn the learner
// opened with a message of their own — a route may be designed, revised or
// started again on what they wrote there.
func (e *AgentEngine) designUnaskedRefusal(name string) *types.ToolResult {
	if !strings.EqualFold(name, agenttools.ToolMasteryDesignPath) || e.masteryTurn == nil ||
		!e.masteryTurn.FromCard {
		return nil
	}
	return &types.ToolResult{
		Success: false,
		Error:   mastery.DesignUnaskedRefusal,
		Output:  mastery.DesignUnaskedRefusal,
	}
}

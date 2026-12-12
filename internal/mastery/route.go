package mastery

// Designing a route inside the conversation: the card a designed route travels
// on, and what a turn reads while the route is still a draft. This is this
// repository's own: upstream builds its outline outside the tutor's loop.

import (
	"bytes"
	"encoding/json"
)

// RouteCardKey is where a designed route travels in a mastery_design_path
// result, beside the tool's own payload.
const RouteCardKey = "mastery_route"

// RouteActionAwaitingConfirmation is mastery_status.next.action on a path
// whose route is on the learner's card and has not been started.
const RouteActionAwaitingConfirmation = "awaiting_confirmation"

// RouteFailureKey is where the reason a route could not be designed or
// started travels in a failed result.
const RouteFailureKey = "mastery_route_failure"

// The reasons a route could not be designed or started, as the card reads one.
const (
	// DesignSourcesMissing: the turn bound nothing a route could be read off.
	DesignSourcesMissing = "sources_missing"
	// DesignSourceNotFound: a knowledge base or document the turn named is
	// not the learner's to read.
	DesignSourceNotFound = "source_not_found"
	// DesignSourcesUnreadable: uploads alone were bound, and no text could be
	// read from them.
	DesignSourcesUnreadable = "sources_unreadable"
	// DesignUnavailable: the model was asked, and never answered a valid route.
	DesignUnavailable = "outline_unavailable"
	// DesignNoModel: the workspace has no chat model to design a route with.
	DesignNoModel = "no_outline_model"
	// DesignStaleRoute: the card the learner acted on shows a route the
	// conversation has left for another.
	DesignStaleRoute = "stale_route"
	// RouteGone is a route whose path is gone, RouteNoOutline one with nothing
	// to teach, and RouteActionFailed anything else that stopped a start.
	RouteGone         = "not_found"
	RouteNoOutline    = "no_outline"
	RouteActionFailed = "action_failed"
)

// SourcesMissingMessage is what the tutor is told when the learner stated a
// goal and bound nothing to design a route from.
const SourcesMissingMessage = "No material is bound to this conversation, so there is nothing to design a route " +
	"from. Ask the learner to bind a knowledge base, a file, an uploaded attachment or an image in the input " +
	"box, and to send the goal again. Do not invent a route from memory."

// StaleRouteMessage is what the tutor is told when the learner acted on the
// card of a route the conversation is no longer on.
const StaleRouteMessage = "The learner acted on the card of a route this conversation has left, so nothing " +
	"was done. Do not act on that route. Say so to the learner in their own language, and point them to " +
	"the route the conversation is on now."

// RouteFailureMessage is what the tutor is told of a route that could not be
// designed or started: the reason put in its terms, and what not to do about it.
func RouteFailureMessage(reason string) string {
	switch reason {
	case DesignSourcesMissing:
		return SourcesMissingMessage
	case DesignSourcesUnreadable:
		return "The uploaded material holds no text a route can be read from — an image-only or scanned " +
			"file, perhaps. Tell the learner so in their own language, and ask them to bind material " +
			"with readable text. Do not invent a route from memory."
	case DesignSourceNotFound:
		return "A knowledge base or document the route was to be designed from is not found. Tell the " +
			"learner so in their own language, and ask them to bind it again. Do not invent a route " +
			"from memory."
	case DesignNoModel:
		return "The workspace has no chat model to design a route with. Tell the learner so in their " +
			"own language: it has to be configured before a route can be designed. Do not invent a " +
			"route from memory."
	case DesignStaleRoute:
		return StaleRouteMessage
	case DesignUnavailable:
		return "The route could not be designed: the model was asked, and never answered a valid one. " +
			"You may call mastery_design_path once more with the same arguments; if it fails again, " +
			"tell the learner so in their own language and ask them to send the goal again. " +
			"Do not invent a route from memory."
	}
	return "What the learner asked of the route's card could not be done. Tell the learner so in their " +
		"own language; do not pose, grade or assess, and do not retry it yourself."
}

// DesignUnaskedRefusal is the result of a mastery_design_path call the turn
// puts back: the learner did not ask for the route to be designed in the
// message the turn answers — they acted on a card — so the route stands as it
// is and is taught. A route designed here would replace one they had just
// confirmed, or set one aside they were partway through, on the tutor's own
// reading of what they said in an earlier turn.
const DesignUnaskedRefusal = "The route was NOT designed: the learner did not ask for it in this message. " +
	"They acted on a card — confirmed a route, or answered or declined a question — and the route stands " +
	"as it is. Teach it: follow mastery_status.next. If the route seems not to suit something they said " +
	"earlier, say so in a sentence and leave the choice to them: they can ask for a change in their own " +
	"words, or press the route card's button. Do not call mastery_design_path again in this reply."

// DraftRefusalMessage is the result of a tool that poses, grades, assesses or
// moves a path whose route is still a draft on the learner's card.
func DraftRefusalMessage(tool string) string {
	return "The route is a draft on the learner's card and nothing is studied until they confirm it, so " + tool +
		" has nothing to act on. Do not pose, grade or assess yet: the learner starts the route on its card," +
		" or you call mastery_confirm_path once they agree to start."
}

// DraftStatusPayload is the status of a path whose route is still a draft: the
// path as the learner knows it, the route on its card — so the tutor can speak
// of what it holds — and the one thing to do with it next. It carries no map
// and no stages: nothing on the path has been studied.
func DraftStatusPayload(progress *LearningProgress, identity StatusIdentity) map[string]any {
	sources := identity.Sources
	if sources == nil {
		sources = []map[string]any{}
	}
	route := RouteModules(progress)
	if route == nil {
		route = []map[string]any{}
	}
	return map[string]any{
		"status":        "draft",
		"path_revision": progress.Version,
		"path_id":       identity.PathID,
		"path_name":     identity.PathName,
		"goal":          identity.Goal,
		"sources":       sources,
		"route":         route,
		"next": map[string]any{
			"action": RouteActionAwaitingConfirmation,
			"reason": "The route is on the learner's card. Nothing is studied until they confirm it there.",
		},
	}
}

// DraftStatusTool is mastery_status on a path whose route is still a draft:
// the path as the learner knows it, and the one thing to do with it next.
func DraftStatusTool(store SemanticStore, identity StatusIdentity) (*ToolOutcome, error) {
	var payload map[string]any
	if err := store.Mutate(func(tx InteractionTx) error {
		payload = DraftStatusPayload(tx.Progress(), identity)
		return nil
	}); err != nil {
		return nil, err
	}
	return &ToolOutcome{
		Success:  true,
		Content:  toolJSONText(payload),
		Metadata: map[string]any{"mastery_status": payload},
	}, nil
}

// ConfirmPayload is the result of mastery_confirm_path: the route the learner
// confirmed, as started, at the revision it was started on.
func ConfirmPayload(pathID string, revision int64) map[string]any {
	return map[string]any{"path_id": pathID, "status": "active", "path_revision": revision}
}

// RouteModules is the route as it stands, module by module: each with its
// objective and its objectives. What a revision of it is shown, and what a
// draft's status carries so the tutor can speak of the route on its card. An
// objective of a route cut from a learning graph names the wiki page it teaches.
func RouteModules(progress *LearningProgress) []map[string]any {
	modules := make([]map[string]any, 0, len(progress.Modules))
	for _, module := range progress.Modules {
		points := make([]map[string]any, 0, len(module.KnowledgePoints))
		for _, knowledge := range module.KnowledgePoints {
			point := map[string]any{"name": knowledge.Name, "type": string(knowledge.Type)}
			if requirement := knowledge.Requirement(); requirement != RequirementMaster {
				point["requirement"] = string(requirement)
			}
			if page := PageRefDict(knowledge.Page); page != nil {
				point["page"] = page
			}
			points = append(points, point)
		}
		shown := map[string]any{"name": module.Name, "knowledge_points": points}
		if module.Objective != "" {
			shown["objective"] = module.Objective
		}
		modules = append(modules, shown)
	}
	return modules
}

// RouteBrief is the route as it stands, as JSON, for a revision of it to be
// told what it is changing.
func RouteBrief(progress *LearningProgress) string {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(RouteModules(progress)); err != nil {
		return "[]"
	}
	return string(bytes.TrimSuffix(text.Bytes(), []byte("\n")))
}

// ConfirmSeed states that the learner confirmed the route on its card and the
// engine has started the path: the tutor's part is to begin the first
// objective.
const ConfirmSeed = "[Mastery] The learner confirmed the route on its card and the engine has " +
	"already started the path. The route card shows it as started. Begin the first objective: " +
	"follow mastery_status.next in this same reply — a short word on where the route begins, " +
	"then the question or the teaching that next asks for. Do not describe the whole route again, " +
	"and do not call mastery_design_path: they chose this route, and a call for another one is refused."

// RedesignSeed states that the route was designed again at the learner's
// request on its card: the new route awaits their confirmation.
const RedesignSeed = "[Mastery] The learner asked on the route's card to have it designed again. " +
	"The engine has already done so: the new route is on its card and awaits their confirmation. " +
	"Do not pose, grade or assess anything, and do not call mastery_design_path again. " +
	"Say in a sentence or two what the new route does, and ask them to confirm it on the card."

// ActionFailedSeed states that what the learner asked of a route's card could
// not be done, without the engine's own words for it.
const ActionFailedSeed = "[Mastery] The learner acted on the route's card, but the engine could not do " +
	"what they asked, and the card says so. Tell the learner it did not work and what they can do " +
	"instead; do not pose, grade or assess, and do not retry the action yourself."

// CoverSeed states that the route was designed again with the files it had
// left out in mind, at the learner's request on its card: the new route
// awaits their confirmation.
const CoverSeed = "[Mastery] The learner asked on the route's card to have the files it left out " +
	"covered. The engine has already designed the route again with them in mind: the new route is " +
	"on its card and awaits their confirmation. Do not pose, grade or assess anything, and do not " +
	"call mastery_design_path again. Say in a sentence or two how the route changed, and ask them " +
	"to confirm it on the card."

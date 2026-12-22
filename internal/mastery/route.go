package mastery

// Designing a route inside the conversation: the card a designed route travels
// on, and what a turn reads while the route is still a draft. This is this
// repository's own: upstream builds its outline outside the tutor's loop.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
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
	// DesignNothingToContinue: the learner asked for the route to go on from
	// where the one on their card ends, and no page was left after it to
	// design from.
	DesignNothingToContinue = "nothing_to_continue"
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
	case DesignNothingToContinue:
		return "The learner asked for the route to go on from where the one on their card ends, but " +
			"nothing is left to design from: everything that comes after it is already on a route of " +
			"theirs. Tell the learner so in their own language — they have covered what there was — " +
			"and do not design a route that repeats what the earlier ones cover. Do not invent a " +
			"route from memory."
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
			point := map[string]any{
				"name": progress.SafeName(knowledge.Name, progress.ObjectiveFallback()),
				"type": string(knowledge.Type),
			}
			if requirement := knowledge.Requirement(); requirement != RequirementMaster {
				point["requirement"] = string(requirement)
			}
			if page := PageRefDict(knowledge.Page); page != nil {
				point["page"] = page
			}
			points = append(points, point)
		}
		shown := map[string]any{
			"name":             progress.SafeName(module.Name, progress.ModuleFallback()),
			"knowledge_points": points,
		}
		if module.Objective != "" {
			shown["objective"] = progress.SafeText(module.Objective)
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

// RoutePage is a page a route covers, as the route that goes on from it is
// told of it.
type RoutePage struct {
	Slug  string
	Title string
}

// RoutePages is the route as it stands, page by page: every page its
// objectives teach, each once, in the order of the route. Empty on a route
// designed without a learning graph.
func RoutePages(progress *LearningProgress) []RoutePage {
	pages := []RoutePage{}
	if progress == nil {
		return pages
	}
	seen := map[string]bool{}
	for _, module := range progress.Modules {
		for _, knowledge := range module.KnowledgePoints {
			if knowledge.Page == nil || knowledge.Page.Slug == "" || seen[knowledge.Page.Slug] {
				continue
			}
			seen[knowledge.Page.Slug] = true
			pages = append(pages, RoutePage{Slug: knowledge.Page.Slug, Title: knowledge.Page.Title})
		}
	}
	return pages
}

// RouteCoverage is what the route and the routes before it already covered:
// CoveredBefore, then the route's own pages, each once. A route designed on
// from this one is designed without any of them, and keeps the whole list as
// its own CoveredBefore — so going on again and again never comes back.
func RouteCoverage(progress *LearningProgress) []string {
	covered := []string{}
	seen := map[string]bool{}
	add := func(slug string) {
		if slug == "" || seen[slug] {
			return
		}
		seen[slug] = true
		covered = append(covered, slug)
	}
	if progress != nil {
		for _, slug := range progress.CoveredBefore {
			add(slug)
		}
		for _, page := range RoutePages(progress) {
			add(page.Slug)
		}
	}
	return covered
}

// RouteDigest is what the design of a route is told of the route the session
// is on and of the routes before it, as a design prompt shows it: the route by
// its modules and the pages each teaches, and the routes before it by their
// pages alone — what is finished is kept to a list, as a compacted summary
// keeps it. name is what the learner knows the route by; titles names a page
// of the earlier routes, which the route itself does not carry. The block is
// bounded the way a revision's route is (outlineRouteRunes).
func RouteDigest(language, name string, progress *LearningProgress, titles map[string]string) string {
	if progress == nil {
		return ""
	}
	page := func(routePage RoutePage) string {
		title := PyStrip(routePage.Title)
		if title == "" {
			title = PyStrip(titles[routePage.Slug])
		}
		if title == "" {
			return routePage.Slug
		}
		return routePage.Slug + " " + title
	}
	var text bytes.Buffer
	zh := outlineLanguage(language) == "zh"
	if zh {
		text.WriteString("学习者已经看过的路线（它们各自原样保留，不会被修改）：\n")
		if title := PyStrip(name); title != "" {
			text.WriteString("上一条路线「" + title + "」：\n")
		} else {
			text.WriteString("上一条路线：\n")
		}
	} else {
		text.WriteString("The routes the learner has already been shown (each stands as it was):\n")
		if title := PyStrip(name); title != "" {
			text.WriteString("The last route, \"" + title + "\":\n")
		} else {
			text.WriteString("The last route:\n")
		}
	}
	seen := map[string]bool{}
	for _, module := range progress.Modules {
		pages := []string{}
		for _, knowledge := range module.KnowledgePoints {
			if knowledge.Page == nil || knowledge.Page.Slug == "" || seen[knowledge.Page.Slug] {
				continue
			}
			seen[knowledge.Page.Slug] = true
			pages = append(pages, page(RoutePage{Slug: knowledge.Page.Slug, Title: knowledge.Page.Title}))
		}
		if len(pages) == 0 {
			continue
		}
		text.WriteString("- " + PyStrip(module.Name) + ": " + strings.Join(pages, "; ") + "\n")
	}
	earlier := []string{}
	for _, slug := range progress.CoveredBefore {
		if seen[slug] {
			continue
		}
		seen[slug] = true
		earlier = append(earlier, page(RoutePage{Slug: slug}))
	}
	if len(earlier) > 0 {
		if zh {
			text.WriteString("更早的路线已经覆盖的页面（" + strconv.Itoa(len(earlier)) + " 个）：" +
				strings.Join(earlier, "; ") + "\n")
		} else {
			text.WriteString("Pages the routes before it already covered (" + strconv.Itoa(len(earlier)) +
				"): " + strings.Join(earlier, "; ") + "\n")
		}
	}
	return clampRunes(strings.TrimRightFunc(text.String(), isPySpace), outlineRouteRunes)
}

// ReidentifyModules gives modules the ids a route designed for pathID from
// the start would have given them — a module by its place, an objective by its
// place in its module — and points every prerequisite at the objective it
// named. For a route designed under the id of the route it goes on from,
// before what the learner asked was read as going on.
func ReidentifyModules(modules []*LearningModule, pathID string) {
	renamed := map[string]string{}
	for index, module := range modules {
		moduleID := fmt.Sprintf("%s_m%d", pathID, index)
		for kpIndex, knowledge := range module.KnowledgePoints {
			renamed[knowledge.ID] = fmt.Sprintf("%s_kp%d", moduleID, kpIndex)
		}
		module.ID = moduleID
	}
	for _, module := range modules {
		for _, knowledge := range module.KnowledgePoints {
			knowledge.ID, knowledge.ModuleID = renamed[knowledge.ID], module.ID
			for at, prerequisite := range knowledge.PrerequisiteIDs {
				knowledge.PrerequisiteIDs[at] = renamed[prerequisite]
			}
		}
	}
}

// ContinueRequest is what a route that goes on from another is told the
// learner asked, when a card's button asked it and they wrote nothing.
func ContinueRequest(language string) string {
	if outlineLanguage(language) == "zh" {
		return "跳过这条路线已经讲到的内容，从它结束的地方继续向后设计。"
	}
	return "Skip what this route already covers and go on from where it ends."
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
	"on their card and awaits their confirmation. Do not pose, grade or assess anything, and do not " +
	"call mastery_design_path again. Say in a sentence or two how the route changed, and ask them " +
	"to confirm it on the card."

// ContinueSeed states that the learner asked to go on from the route on its
// card: what comes after it is designed as a route of its own, which awaits
// their confirmation, and the route it goes on from stands as it was.
const ContinueSeed = "[Mastery] The learner asked to skip the route on its card and go on from " +
	"where it ends. The engine has already designed what comes after it as a route of its own: it " +
	"is on their card and awaits their confirmation, and the route it goes on from stands as it " +
	"was — its progress stays there. Do not pose, grade or assess anything, and do not call " +
	"mastery_design_path again. Say in a sentence or two where the new route picks up and what it " +
	"covers, and ask them to confirm it on the card."

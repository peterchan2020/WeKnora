package tools

// The tutor's two tools for a route itself: one designs it from what the turn
// bound and puts it on the learner's card, the other starts it once they agree.
// Both find the session the turn is on, and never a path the model named.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// routeTurn is a turn a route is designed in: the tenant's request, a signed-in
// learner, and what the turn bound.
func routeTurn(materials *types.MasteryMaterials) context.Context {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "learner")
	return WithToolExecContext(ctx, &ToolExecContext{
		SessionID: "session-1", AssistantMessageID: "turn-1", MasteryMaterials: materials,
	})
}

var routeMaterials = &types.MasteryMaterials{
	KnowledgeBaseIDs: []string{"kb-1"},
	Attachments:      []types.MasteryText{{Name: "notes.pdf", Content: "Eigenvalues"}},
}

var designedRoute = &types.MasteryPathDesign{MasteryPathView: &types.MasteryPathView{
	ID: "path-1", Name: "Linear algebra", Goal: "Diagonalise a matrix", Status: types.MasteryPathDraft,
	Modules: []types.MasteryModuleView{{
		ID: "path-1_m0", Name: "Foundations",
		KnowledgePoints: []types.MasteryObjectiveView{{ID: "path-1_m0_kp0", Name: "Eigenvalues", Type: "memory"}},
	}},
}, UnplacedThemes: []string{"Jordan form"}}

func designCall(fake *fakeMasteryService, args string) (*types.ToolResult, error) {
	return NewMasteryTool(ToolMasteryDesignPath, fake, types.MasteryModels{}).Execute(routeTurn(routeMaterials), json.RawMessage(args))
}

// A designed route goes on the learner's card and ends the turn: the result
// carries the card, and tells the tutor that nothing follows it.
func TestMasteryDesignPathPutsTheRouteOnTheCard(t *testing.T) {
	fake := newFakeMasteryService()
	fake.design = designedRoute
	result, err := designCall(fake,
		`{"goal":"  Diagonalise a matrix ","instructions":"more practice","restart":true}`)
	require.NoError(t, err)
	require.Equal(t, []string{ToolMasteryDesignPath}, fake.calls, "a design needs no path to be looked up")
	require.Equal(t, types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Instructions: "more practice", Restart: true, Materials: routeMaterials,
	}, fake.request)

	require.True(t, result.Success)
	require.Empty(t, result.Error)
	require.Equal(t, map[string]any{
		"display_type":       "mastery_route",
		mastery.RouteCardKey: designedRoute,
		"mastery_design": map[string]any{
			"status": "draft", "path_id": "path-1", "path_name": "Linear algebra",
			"goal": "Diagonalise a matrix", "module_count": 1, "unplaced_themes": []string{"Jordan form"},
		},
	}, result.Data)
	require.Contains(t, result.Output, `"unplaced_themes":["Jordan form"]`)
	require.Contains(t, result.Output, "THE TURN ENDS HERE")
	// The card is what the client draws the result by, and the call ends the
	// turn the way posing a question does.
	require.Equal(t, mastery.DisplayTypeMasteryRoute, MasteryDisplayType(ToolMasteryDesignPath))
	require.True(t, IsTerminalCardTool(ToolMasteryDesignPath))
	require.False(t, IsTerminalCardTool(ToolMasteryConfirmPath))
	// Designing reads the material and waits on the model: it may run longer.
	require.Greater(t, NewMasteryTool(ToolMasteryDesignPath, nil, types.MasteryModels{}).(*MasteryTool).ExecutionTimeout(),
		time.Minute)
	require.Zero(t, NewMasteryTool(ToolMasteryConfirmPath, nil, types.MasteryModels{}).(*MasteryTool).ExecutionTimeout())
}

// The learner's own words travel beside the goal: the goal is the tutor's
// paraphrase of what they wrote, and a route cut from a problem is cut from
// the attempt in their message, not from the paraphrase.
func TestMasteryDesignPathHandsOverTheLearnersOwnWords(t *testing.T) {
	fake := newFakeMasteryService()
	fake.design = designedRoute
	const ownWords = "I tried this problem on my own and got 588 eggs. Here is my work: 10 - 2 = 8, 8 + 7 = 15."
	ctx := routeTurn(routeMaterials)
	exec, _ := ToolExecFromContext(ctx)
	exec.UserQuery = ownWords

	result, err := NewMasteryTool(ToolMasteryDesignPath, fake, types.MasteryModels{}).Execute(ctx,
		json.RawMessage(`{"goal":"Word problems about eggs"}`))
	require.NoError(t, err)
	require.True(t, result.Success)
	require.Equal(t, ownWords, fake.request.LearnerMessage)
	require.Equal(t, "Word problems about eggs", fake.request.Goal, "the tutor's summary goes as the goal")
}

// A route that goes on from the one on the card asks for it by its flag, with
// the learner's words beside it and no goal; the result tells the tutor which
// route it goes on from, to say where this one picks up.
func TestMasteryDesignPathGoesOnFromTheRouteOnTheCard(t *testing.T) {
	fake := newFakeMasteryService()
	fake.design = &types.MasteryPathDesign{
		MasteryPathView: &types.MasteryPathView{
			ID: "path-2", Name: "Linear algebra (continued)", Status: types.MasteryPathDraft,
			Modules: []types.MasteryModuleView{{ID: "path-2_m0", Name: "Determinants"}},
		},
		Continuation: &types.MasteryContinuation{
			FromPathID: "path-1", FromName: "Linear algebra", CoveredPages: 6,
		},
	}
	tool := NewMasteryTool(ToolMasteryDesignPath, fake, types.MasteryModels{}).(*MasteryTool)
	require.NoError(t, tool.ValidateArguments(json.RawMessage(`{"continue_route":true,"instructions":" skip these "}`)))
	// A word where the flag goes is the schema's to refuse.
	require.Error(t, tool.ValidateArguments(json.RawMessage(`{"continue_route":"yes"}`)))

	result, err := designCall(fake, `{"continue_route":true,"instructions":" skip these "}`)
	require.NoError(t, err)
	require.True(t, result.Success)
	require.Equal(t, types.MasteryDesignRequest{
		Instructions: "skip these", Continue: true, Materials: routeMaterials,
	}, fake.request)
	designed := result.Data["mastery_design"].(map[string]any)
	require.Equal(t, map[string]any{
		"path_id": "path-1", "path_name": "Linear algebra", "pages_left_out": 6,
	}, designed["goes_on_from"])
	// The tutor is told where this route picks up, and that the one before it
	// stands: what a learner reads comes from the tutor, not the card.
	notes := fmt.Sprint(designed["design_notes"])
	require.Contains(t, notes, `This route goes on from where the learner's route "Linear algebra" ends`)
	require.Contains(t, notes, "6 page(s)")

	// The flag is read only as the boolean it is; a word is no flag.
	fake = newFakeMasteryService()
	fake.design = designedRoute
	_, err = designCall(fake, `{"restart":true,"continue_route":"yes"}`)
	require.NoError(t, err)
	require.False(t, fake.request.Continue)
	// A design that is not going on from anything carries no word of it.
	result, err = designCall(fake, `{"restart":true}`)
	require.NoError(t, err)
	designed = result.Data["mastery_design"].(map[string]any)
	require.NotContains(t, designed, "goes_on_from")
	require.NotContains(t, fmt.Sprint(designed["design_notes"]), "goes on from")
}

// A first design is named by its goal. Only a route already on the card — one
// the session is on — can be revised or designed again without one.
func TestMasteryDesignPathNeedsAGoalOnNoPath(t *testing.T) {
	unbound := newFakeMasteryService()
	unbound.binding = nil
	result, err := designCall(unbound, `{"instructions":"more practice"}`)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Contains(t, result.Error, "needs the learner's goal")
	require.Equal(t, []string{"session:session-1"}, unbound.calls, "nothing is designed")

	bound := newFakeMasteryService()
	bound.design = designedRoute
	result, err = designCall(bound, `{"restart":true}`)
	require.NoError(t, err)
	require.True(t, result.Success)
	require.Equal(t, types.MasteryDesignRequest{Restart: true, Materials: routeMaterials}, bound.request)

	// The binding that cannot be read is the tool's failure, named after it.
	broken := newFakeMasteryService()
	broken.bindingErr = errors.New("the store is down")
	_, err = designCall(broken, `{"restart":true}`)
	require.ErrorContains(t, err, ToolMasteryDesignPath+": ")
	require.ErrorContains(t, err, "the store is down")
}

// A route that cannot be designed is a failed result carrying the reason the
// card reads, and what the tutor is to do about it — never an error, so the
// card can say what went wrong.
func TestMasteryDesignPathReportsWhyItCouldNot(t *testing.T) {
	cases := []struct {
		err    error
		reason string
		said   string
	}{
		{interfaces.ErrMasterySourcesRequired, mastery.DesignSourcesMissing, mastery.SourcesMissingMessage},
		{interfaces.ErrMasterySourcesUnreadable, mastery.DesignSourcesUnreadable, "holds no text"},
		{interfaces.ErrMasterySourceNotFound, mastery.DesignSourceNotFound, "is not found"},
		{interfaces.ErrMasteryNoOutlineModel, mastery.DesignNoModel, "no chat model"},
		{interfaces.ErrMasteryOutlineUnavailable, mastery.DesignUnavailable, "once more"},
		{interfaces.ErrMasteryNothingToContinue, mastery.DesignNothingToContinue, "nothing is left to design from"},
	}
	for _, tc := range cases {
		fake := newFakeMasteryService()
		fake.err = tc.err
		result, err := designCall(fake, `{"goal":"Diagonalise a matrix"}`)
		require.NoError(t, err, tc.reason)
		require.False(t, result.Success, tc.reason)
		require.Equal(t, map[string]any{
			"display_type":          mastery.DisplayTypeMasteryRoute,
			mastery.RouteFailureKey: map[string]any{"reason": tc.reason},
		}, result.Data, tc.reason)
		require.Equal(t, result.Error, result.Output, tc.reason)
		require.Contains(t, result.Output, tc.said, tc.reason)
		require.Contains(t, result.Output, "Do not invent a route from memory", tc.reason)
	}

	// Anything else is not a refusal the learner can act on: it is the tool's
	// failure, named after it.
	_, err := designCall(&fakeMasteryService{err: errors.New("the store is down")}, `{"goal":"x"}`)
	require.ErrorContains(t, err, "the store is down")
}

// The files the learner asked to see covered are handed to the design by name,
// and only the names in the list. What the design left out or could not read
// is said to the tutor beside the card — it is the tutor's to tell the learner
// — and travels in the summary, so a later turn reads the same of it.
func TestMasteryDesignPathTellsTheTutorWhatTheDesignLeftOut(t *testing.T) {
	missing := []types.MasteryMissingDocument{{Label: "Linear algebra notes", Document: "Lecture 2"}}
	for i := 3; i <= 10; i++ {
		missing = append(missing, types.MasteryMissingDocument{Document: fmt.Sprintf("Lecture %d", i)})
	}
	fake := newFakeMasteryService()
	fake.design = &types.MasteryPathDesign{
		MasteryPathView: designedRoute.MasteryPathView,
		Coverage:        &types.MasteryCoverage{Documents: 12, Covered: 2, Reported: true, Missing: missing},
		UnavailableSources: []types.MasterySource{{
			Kind: types.MasterySourceKnowledgeBase, ID: "kb-2", Label: "Scans",
			Unavailable: true, UnavailableReason: mastery.OutlineUnreadableReason,
		}},
		DiscardedModules: []types.MasteryDiscardedModule{{Index: 4, Reason: "knowledge_points is not a list"}},
	}
	result, err := designCall(fake, `{"goal":"Diagonalise a matrix","must_cover":[" Lecture 2 ", 7, " "]}`)
	require.NoError(t, err)
	require.Equal(t, []string{"Lecture 2"}, fake.request.MustCover, "only the names in the list are asked for")
	require.True(t, result.Success)
	for _, said := range []string{
		"9 of the learner's 12 files have no region in this route: Lecture 2, Lecture 3, Lecture 4, Lecture 5, " +
			"Lecture 6, Lecture 7, Lecture 8, Lecture 9. … and 1 more (the card lists them).",
		"These materials could not be read, so the route is not built from what they hold: Scans.",
		"1 drafted region(s) could not be used and are not in the route; do not promise them.",
		"THE TURN ENDS HERE",
	} {
		require.Contains(t, result.Output, said)
	}
	// The card is handed the whole of it; a later turn reads the same of it.
	require.Equal(t, fake.design, result.Data[mastery.RouteCardKey])
	require.Contains(t, CompactToolOutputForHistory(ToolMasteryDesignPath, result),
		"the route is not built from what they hold: Scans")

	// A design with nothing to say says nothing beyond the turn ending.
	fake.design = designedRoute
	result, err = designCall(fake, `{"goal":"Diagonalise a matrix"}`)
	require.NoError(t, err)
	require.Nil(t, fake.request.MustCover)
	require.NotContains(t, result.Output, "design_notes")
}

// A route cut from a knowledge base's learning graph tells the tutor where it
// came from, so it says so when it presents the route; what the graph left out,
// and whether it stood behind the wiki's pages, is said beside that.
func TestMasteryDesignPathTellsTheTutorWhereTheRouteCameFrom(t *testing.T) {
	fake := newFakeMasteryService()
	fake.design = &types.MasteryPathDesign{
		MasteryPathView: designedRoute.MasteryPathView,
		Learning: &types.MasteryLearningRoute{
			Targets:   []types.MasteryPageRef{{Slug: "algebra/eigenvalues", Title: "Eigenvalues"}},
			Omitted:   []types.MasteryPageRef{{Slug: "algebra/dimension", Title: "Dimension"}},
			Relations: []types.MasteryPageRelation{},
		},
	}
	result, err := designCall(fake, `{"goal":"Diagonalise a matrix"}`)
	require.NoError(t, err)
	for _, said := range []string{
		"This route was cut from the knowledge base's learning graph: each objective is one idea of a wiki page, " +
			"the card names the pages, and what a page needs first comes before it.",
		"1 page(s) the goal needs first had no room in this route — the card lists them: do not teach them as " +
			"though they were on it.",
	} {
		require.Contains(t, result.Output, said)
	}
	require.NotContains(t, result.Output, "brought up to date", "a graph up to date with the pages is not mentioned")
	require.Contains(t, CompactToolOutputForHistory(ToolMasteryDesignPath, result), "cut from the knowledge base's "+
		"learning graph")

	// A graph built before the pages changed, and one still being built.
	fake.design.Learning.Omitted = nil
	for _, tc := range []struct{ state, said string }{
		{types.MasteryLearningGraphStale, "it is being brought up to date in the background"},
		{types.MasteryLearningGraphPending, "designed from the wiki's skeleton rather than cut from its pages"},
	} {
		fake.design.LearningGraph = tc.state
		result, err = designCall(fake, `{"goal":"Diagonalise a matrix"}`)
		require.NoError(t, err)
		require.Contains(t, result.Output, tc.said, tc.state)
		require.NotContains(t, result.Output, "had no room in this route")
	}
}

// A route whose pages were weighed against the syllabus of its goal — looked
// up where the learner's web search is on — tells the tutor so, to say so when
// it presents the route; one cut by the graph alone says nothing of a syllabus.
func TestMasteryDesignPathTellsTheTutorTheRouteWasWeighed(t *testing.T) {
	fake := newFakeMasteryService()
	fake.design = &types.MasteryPathDesign{
		MasteryPathView: designedRoute.MasteryPathView,
		Learning: &types.MasteryLearningRoute{
			Targets: []types.MasteryPageRef{{Slug: "algebra/eigenvalues", Title: "Eigenvalues"}},
		},
	}
	result, err := designCall(fake, `{"goal":"Diagonalise a matrix"}`)
	require.NoError(t, err)
	require.NotContains(t, result.Output, "syllabus")

	fake.design.Learning.Weighed = 7
	result, err = designCall(fake, `{"goal":"Diagonalise a matrix"}`)
	require.NoError(t, err)
	require.Contains(t, result.Output, "The pages of the path were weighed against the syllabus of the goal")
}

// Confirming starts the route the session is on and hands the tutor the status
// it carries on from, so it need not ask for it before the first objective.
func TestMasteryConfirmPathStartsTheRouteAndCarriesOn(t *testing.T) {
	fake := newFakeMasteryService()
	fake.confirmed = &types.MasteryPath{ID: "path-1", Status: types.MasteryPathActive, Revision: 4}
	fake.outcome = &mastery.ToolOutcome{
		Success: true, Content: `{"next":{"action":"probe"}}`,
		Metadata: map[string]any{"mastery_status": map[string]any{
			"status": "active",
			"next":   map[string]any{"action": "probe", "reason": "the objective is untouched"},
		}},
	}
	result, err := NewMasteryTool(ToolMasteryConfirmPath, fake, types.MasteryModels{}).Execute(routeTurn(nil), nil)
	require.NoError(t, err)
	require.Equal(t, []string{"session:session-1", ToolMasteryConfirmPath, ToolMasteryStatus}, fake.calls,
		"the path is found from the session, then started, then read")
	require.Equal(t, "session-1", fake.session)
	require.Equal(t, mastery.StatusOptions{SessionID: "session-1"}, fake.status)

	require.True(t, result.Success)
	// The card reads the payload; the status travels in the text alone.
	require.Equal(t, map[string]any{ToolMasteryConfirmPath: mastery.ConfirmPayload("path-1", 4)}, result.Data)
	require.NotContains(t, result.Data, "display_type")
	require.Contains(t, result.Output, `"path_revision":4`)
	require.Contains(t, result.Output, `"action":"probe"`)
}

func TestMasteryConfirmPathRefusesWhatItCannotStart(t *testing.T) {
	// A session on no path has no route to start.
	unbound := newFakeMasteryService()
	unbound.binding = nil
	result, err := NewMasteryTool(ToolMasteryConfirmPath, unbound, types.MasteryModels{}).Execute(routeTurn(nil), nil)
	require.NoError(t, err)
	require.Equal(t, mastery.NoPathMessage, result.Error)
	require.Nil(t, result.Data)

	// What stopped the start is said in general terms, with the reason the
	// card reads.
	stopped := newFakeMasteryService()
	stopped.err = errors.New("the path is archived")
	result, err = NewMasteryTool(ToolMasteryConfirmPath, stopped, types.MasteryModels{}).Execute(routeTurn(nil), nil)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Equal(t, map[string]any{
		"display_type":          mastery.DisplayTypeMasteryRoute,
		mastery.RouteFailureKey: map[string]any{"reason": mastery.RouteActionFailed},
	}, result.Data)
	require.Equal(t, mastery.RouteFailureMessage(mastery.RouteActionFailed), result.Output)

	// A status that cannot be read is the tool's failure, named after it.
	broken := newFakeMasteryService()
	broken.confirmed = &types.MasteryPath{ID: "path-1"}
	broken.statusErr = errors.New("the store is down")
	_, err = NewMasteryTool(ToolMasteryConfirmPath, broken, types.MasteryModels{}).Execute(routeTurn(nil), nil)
	require.ErrorContains(t, err, "the store is down")
}

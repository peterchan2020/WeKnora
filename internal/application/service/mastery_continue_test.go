package service

// A route that goes on from the one the learner already has: asked for from
// the card or by its flag, it is a route of its own, the route before it
// stands, and asking to go on again goes on from the newest — past everything
// the routes before covered. It is the next stretch of the program the first
// was cut for, and no page is put to the model to choose from: it is asked
// only what the route is called.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// lineLearning is a material of pages in a row, one idea to a page: nothing
// needs anything first, so what a route covers is exactly what it takes.
func lineLearning(count int) *mastery.LearningGraph {
	pages := make([]*mastery.LearningPage, 0, count)
	for index := 0; index < count; index++ {
		slug := fmt.Sprintf("p%03d", index)
		pages = append(pages, &mastery.LearningPage{Slug: slug, Title: "Page " + slug, Order: index, Version: 1,
			Teachable: true, Ideas: []mastery.LearningIdea{{ID: "k1", Name: "Idea " + slug, Type: mastery.KnowledgeConcept}}})
	}
	return &mastery.LearningGraph{Pages: pages}
}

// lineSlugs is a run of a line material's pages, from first, count long.
func lineSlugs(first, count int) []string {
	slugs := make([]string, 0, count)
	for index := first; index < first+count; index++ {
		slugs = append(slugs, fmt.Sprintf("p%03d", index))
	}
	return slugs
}

// quotedList is the slugs as a reply's targets list writes them.
func quotedList(slugs []string) string {
	quoted := make([]string, 0, len(slugs))
	for _, slug := range slugs {
		quoted = append(quoted, `"`+slug+`"`)
	}
	return strings.Join(quoted, ",")
}

// openingTargets puts the goal on the first ten pages of the line material:
// they stand on nothing and nothing stands on them, so nothing else comes
// with them.
func openingTargets() string {
	return `{"targets":[` + quotedList(lineSlugs(0, 10)) + `]}`
}

// openingReplies is what the model says of a first route over the line
// material: which pages the goal is met by, and what the route is called.
func openingReplies() []string {
	return []string{openingTargets(), `{"name":"The opening","description":"Where it starts."}`}
}

// taughtPages is every page a designed route teaches, in the order of the
// route.
func taughtPages(design *types.MasteryPathDesign) []string {
	slugs := []string{}
	for _, module := range design.Modules {
		for _, page := range module.Pages {
			slugs = append(slugs, page.Slug)
		}
	}
	return slugs
}

// A route that goes on from the one the learner already has is the next
// stretch of the same program the first was cut for: no page is put to the
// model to choose from — it is asked only what the route is called — no page
// goes on a route twice, and what the routes are cut for is read from the
// route before's own state, so the stretch after this one is cut from the
// same program again.
func TestMasteryServiceDesignPathGoesOnFromARouteCutFromTheGraph(t *testing.T) {
	f := newBuildFixture(t)
	f.withLearning(lineLearning(60))
	ctx := englishContext()
	f.model.replies = openingReplies()
	first, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "the whole book", Materials: theBase(),
	})
	require.NoError(t, err)
	// A first route is a stretch of the program, not the pages the goal was put
	// on alone: it holds what a route holds.
	require.Equal(t, lineSlugs(0, 20), taughtPages(first))
	require.Nil(t, first.Continuation, "a first route goes on from none")

	// Going on: a route of its own, the twenty pages after the ones the first
	// covered.
	f.model.replies = append(f.model.replies, `{"name":"Going on","description":"What comes next."}`)
	second, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Continue: true})
	require.NoError(t, err)
	require.Equal(t, "path-2", second.ID, "a route that goes on is a route of its own, draft or not")
	require.Equal(t, types.MasteryPathDraft, second.Status)
	require.Equal(t, "Going on", second.Name)
	require.Equal(t, lineSlugs(20, 20), taughtPages(second))
	require.Len(t, f.model.requests, 3, "asked which pages the first route is for, and what each route is called")
	require.Contains(t, f.model.requests[2].messages[0].Content, "goes on from one the learner already has",
		"the route is named as going on")
	require.NotContains(t, f.model.requests[2].messages[0].Content, `"slug":"`,
		"no page is put to the model to choose from on a route that goes on")

	// Where the new route stands to the one before it travels with it.
	require.Equal(t, &types.MasteryContinuation{
		FromPathID: first.ID, FromName: "The opening", CoveredPages: 20,
	}, second.Continuation)
	progress, err := f.service.LoadState(ctx, 7, second.ID)
	require.NoError(t, err)
	require.Equal(t, first.ID, progress.ContinuedFrom)
	require.Equal(t, lineSlugs(0, 20), progress.CoveredBefore)
	require.True(t, progress.PrerequisiteGating)
	// The next stretch is cut from the program the first was cut for, read from
	// the route before's own state.
	kept, err := f.service.LoadState(ctx, 7, first.ID)
	require.NoError(t, err)
	require.NotNil(t, kept.RoutePlan, "a route cut from a graph keeps what it was cut for")
	require.Equal(t, kept.RoutePlan, progress.RoutePlan,
		"the route that goes on reads the program from the route before's state")
	// What nothing is scheduled for the sake of is the rest of the wiki: every
	// objective of a stretch that goes on asks no more than a hearing.
	for _, module := range second.Modules {
		for _, point := range module.KnowledgePoints {
			require.Equal(t, "familiar", point.Requirement, point.ID)
		}
	}
	for _, module := range progress.Modules {
		for _, knowledge := range module.KnowledgePoints {
			require.True(t, strings.HasPrefix(knowledge.ID, "path-2_m"), "filed under its own id: %s", knowledge.ID)
			for _, prerequisite := range knowledge.PrerequisiteIDs {
				require.True(t, strings.HasPrefix(prerequisite, "path-2_"),
					"an objective is gated on another route's: %s", prerequisite)
			}
		}
	}

	// The route it goes on from stands as it was, and the session moved.
	still, err := f.service.GetPath(ctx, 7, "learner", first.ID)
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathDraft, still.Status)
	require.Equal(t, first.Revision, still.Revision)
	binding, err := f.service.SessionPath(ctx, 7, "s1")
	require.NoError(t, err)
	require.Equal(t, second.ID, binding.PathID)
	paths, err := f.service.ListPaths(ctx, 7, "learner")
	require.NoError(t, err)
	require.Len(t, paths, 2, "a route of its own is another path")

	// Going on once more takes the last stretch, so that every page that can be
	// learned is on a route of the learner's.
	f.model.replies = append(f.model.replies, `{"name":"Farther on","description":"The end of it."}`)
	third, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Continue: true})
	require.NoError(t, err)
	require.Equal(t, lineSlugs(40, 20), taughtPages(third))

	// Every page that can be learned is now on a route: there is nothing to go
	// on to, the model is not asked, and nothing is left behind.
	_, err = f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Continue: true})
	require.ErrorIs(t, err, interfaces.ErrMasteryNothingToContinue)
	require.Len(t, f.model.requests, 4, "nothing is put to a model with no page to go on to")
	paths, err = f.service.ListPaths(ctx, 7, "learner")
	require.NoError(t, err)
	require.Len(t, paths, 3)
	binding, err = f.service.SessionPath(ctx, 7, "s1")
	require.NoError(t, err)
	require.Equal(t, third.ID, binding.PathID, "the session stays where it was")

	// Going on from a session on no route is nowhere to go on from.
	_, err = f.service.DesignPath(ctx, 7, "learner", "s-nowhere", types.MasteryDesignRequest{Continue: true})
	require.ErrorIs(t, err, interfaces.ErrMasteryNothingToContinue)
}

// Going on again and again: each route takes up where the newest one ends —
// the next stretch of the same program — and none puts a page on a route
// twice, so the routes tile the material in its own order, and what every
// route before covered is carried on each one.
func TestMasteryServiceDesignPathGoesOnAgainAndAgain(t *testing.T) {
	f := newBuildFixture(t)
	f.withLearning(lineLearning(60))
	ctx := englishContext()
	f.model.replies = openingReplies()
	first, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "the whole book", Materials: theBase(),
	})
	require.NoError(t, err)
	require.Equal(t, lineSlugs(0, 20), taughtPages(first))

	// Going on: the next stretch, as long as a route holds — and no page is put
	// to the model to choose from: it is asked only what the route is called,
	// and told that the route goes on.
	f.model.replies = append(f.model.replies, `{"name":"Going on","description":"What comes next."}`)
	second, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Continue: true})
	require.NoError(t, err)
	require.Equal(t, lineSlugs(20, 20), taughtPages(second))
	require.Equal(t, &types.MasteryContinuation{
		FromPathID: first.ID, FromName: "The opening", CoveredPages: 20,
	}, second.Continuation)
	require.Len(t, f.model.requests, 3, "asked which pages the first route is for, and what each route is called")
	asked := f.model.requests[2].messages[0].Content
	require.Contains(t, asked, "goes on from one the learner already has", "named as going on")
	require.NotContains(t, asked, `"slug":"p005"`, "no page is put to the model to choose from")

	// Going on again: from the newest route — past the first as well. What every
	// route before covered is carried on.
	f.model.replies = append(f.model.replies, `{"name":"Farther on","description":"Still going."}`)
	third, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Continue: true})
	require.NoError(t, err)
	require.Equal(t, lineSlugs(40, 20), taughtPages(third))
	require.Equal(t, &types.MasteryContinuation{
		FromPathID: second.ID, FromName: "Going on", CoveredPages: 40,
	}, third.Continuation)
	progress, err := f.service.LoadState(ctx, 7, third.ID)
	require.NoError(t, err)
	require.Equal(t, second.ID, progress.ContinuedFrom)
	require.Equal(t, lineSlugs(0, 40), progress.CoveredBefore, "what every route before covered, each once")
}

// The learner's own words may ask to go on without the tutor saying so: a
// draft's revision that the model reads as going on is a route of its own
// after all; any other change replaces the draft in place, its own pages free
// to be picked again; and a route designed again is the one route that is
// asked which of what comes next it is for.
func TestMasteryServiceDesignPathReadsGoingOnFromTheWords(t *testing.T) {
	f := newBuildFixture(t)
	f.withLearning(lineLearning(60))
	ctx := englishContext()
	f.model.replies = openingReplies()
	first, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "the whole book", Materials: theBase(),
	})
	require.NoError(t, err)

	// "Skip these and go on": the words are put to the model beside the draft it
	// is changing in place, and its answer that the learner asked to go on makes
	// the design a route of its own after the draft, not a replacement of it.
	f.model.replies = append(f.model.replies, `{"targets":["p020"],"skip_covered":true}`,
		`{"name":"Going on","description":"What comes next."}`)
	second, err := f.service.DesignPath(ctx, 7, "learner", "s1",
		types.MasteryDesignRequest{Instructions: "Skip these and go on from where it ends"})
	require.NoError(t, err)
	require.Equal(t, "path-2", second.ID, "what the words asked for is a route of its own")
	// The draft was never studied, but the learner asked to skip what it holds:
	// the route that goes on from it starts after its pages, as from a route
	// that was, and the routes that go on from that one leave them out too.
	require.Equal(t, lineSlugs(20, 20), taughtPages(second), "the next stretch after the draft's pages")
	require.Equal(t, &types.MasteryContinuation{
		FromPathID: first.ID, FromName: "The opening", CoveredPages: 20,
	}, second.Continuation)
	shown := f.model.requests[2].messages[0].Content
	require.Contains(t, shown, "changed in place", "the draft is shown as the route being changed")
	require.Contains(t, shown, `"slug":"p005"`, "the draft's own pages are this design's to lay out again")
	// The route is the model's reading of the words, not a route the tutor asked
	// to go on: its naming is asked as a revision's, told what the learner said.
	require.Contains(t, f.model.requests[3].messages[0].Content,
		"must answer it: Skip these and go on from where it ends")
	require.Equal(t, "The opening", second.Name, "a revision of a draft keeps the name the learner saw")
	progress, err := f.service.LoadState(ctx, 7, second.ID)
	require.NoError(t, err)
	require.Equal(t, lineSlugs(0, 20), progress.CoveredBefore, "the draft's pages are had by what goes on from it")
	for _, module := range progress.Modules {
		require.True(t, strings.HasPrefix(module.ID, "path-2_m"),
			"designed under the draft's id, filed under its own: %s", module.ID)
		for _, knowledge := range module.KnowledgePoints {
			require.Equal(t, module.ID, knowledge.ModuleID)
			for _, prerequisite := range knowledge.PrerequisiteIDs {
				require.True(t, strings.HasPrefix(prerequisite, "path-2_"), "a prerequisite left on the draft: %s", prerequisite)
			}
		}
	}
	kept, err := f.service.GetPath(ctx, 7, "learner", first.ID)
	require.NoError(t, err)
	require.Equal(t, first.Revision, kept.Revision, "the draft it went on from is not touched")

	// A change the model does not read as going on replaces the draft in place:
	// its own pages are this design's to lay out again, and the next stretch is
	// laid out as it was.
	f.model.replies = append(f.model.replies, `{"targets":["p020"],"skip_covered":false}`,
		`{"name":"Taken slower","description":"The same stretch, once more."}`)
	again, err := f.service.DesignPath(ctx, 7, "learner", "s1",
		types.MasteryDesignRequest{Instructions: "Slow the pace"})
	require.NoError(t, err)
	require.Equal(t, second.ID, again.ID, "a change to a draft replaces it in place")
	require.Equal(t, lineSlugs(20, 20), taughtPages(again), "the same stretch stands again")

	// A route designed again goes on from where its last design did — here from
	// the pages of the draft that was skipped — and is asked which of what comes
	// next it is for. It names one page; too few pages make up the count from
	// what follows it.
	f.model.replies = append(f.model.replies, `{"targets":["p035"]}`,
		`{"name":"Up to here","description":"As far as the learner asked."}`)
	designed, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Restart: true})
	require.NoError(t, err)
	require.Equal(t, second.ID, designed.ID, "designed again in place, as before")
	require.Equal(t, lineSlugs(35, 8), taughtPages(designed), "the page it names, then what follows to a route's least")
	shown = f.model.requests[6].messages[0].Content
	require.Contains(t, shown, "is to be designed again", "designed again, it is asked which of what comes next it is for")
	require.Contains(t, shown, `"slug":"p020"`, "what comes next is put to the model from where the routes before ended")
	require.NotContains(t, shown, `"slug":"p005"`, "what the routes before covered is not put to the model")
}

// A wiki without a learning graph designs what goes on from the skeleton, told
// of the route before it, and the route is a route of its own all the same.
func TestMasteryServiceDesignPathGoesOnFromASkeletonRoute(t *testing.T) {
	f := newBuildFixture(t)
	ctx := englishContext()
	f.model.replies = []string{designedRoute}
	first, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(),
	})
	require.NoError(t, err)

	f.model.replies = append(f.model.replies, designedRoute)
	second, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Continue: true})
	require.NoError(t, err)
	require.Equal(t, "path-2", second.ID, "a route of its own, whatever it is designed from")
	require.Equal(t, &types.MasteryContinuation{FromPathID: first.ID, FromName: first.Name}, second.Continuation)
	shown := f.model.requests[1].messages[1].Content
	require.Contains(t, shown, "<previous_route>")
	require.Contains(t, shown, "This is a new route that goes on from the previous one")
	require.Contains(t, shown, mastery.ContinueRequest("en"), "the design is told what was asked")
	require.NotContains(t, shown, "keep the rest of the previous route")
	still, err := f.service.GetPath(ctx, 7, "learner", first.ID)
	require.NoError(t, err)
	require.Equal(t, first.Revision, still.Revision)

	// Designed again, a route goes on from where its last design did: nothing
	// designed from pages stands before this one.
	f.model.replies = append(f.model.replies, designedRoute)
	again, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Restart: true})
	require.NoError(t, err)
	require.Equal(t, second.ID, again.ID)
	require.Equal(t, &types.MasteryContinuation{FromPathID: first.ID, FromName: first.Name}, again.Continuation)
	require.NotContains(t, f.model.requests[2].messages[1].Content, "<previous_route>", "designed again as never before")
}

// The card's button is done before the tutor is asked anything, published as
// the tool result it is; a card of a route the session left is told so.
func TestMasteryOpenTurnGoesOnFromTheRouteCard(t *testing.T) {
	f := newBuildFixture(t)
	learning := f.withLearning(lineLearning(60))
	ctx := englishContext()
	f.model.replies = openingReplies()
	design, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "the whole book", Materials: theBase(),
	})
	require.NoError(t, err)

	opening, err := f.service.OpenTurn(ctx, 7, "s1", "turn-1", nil, nil, types.MasteryModels{},
		&types.MasteryPathAction{Action: types.MasteryPathActionContinue, PathID: "path-other"})
	require.NoError(t, err)
	call := theRuling(t, opening)
	require.Equal(t, tools.ToolMasteryDesignPath, call.Name)
	require.Equal(t, map[string]any{
		"display_type":          mastery.DisplayTypeMasteryRoute,
		mastery.RouteFailureKey: map[string]any{"reason": mastery.DesignStaleRoute},
	}, call.Result.Data)
	require.Equal(t, mastery.ActionFailedSeed, opening.Seed)

	// The card's button designs the route before the tutor is asked anything,
	// and puts no page to the model: it is asked only what the route is called.
	f.model.replies = append(f.model.replies, `{"name":"Going on","description":"What comes next."}`)
	opening, err = f.service.OpenTurn(ctx, 7, "s1", "turn-2", nil, nil, types.MasteryModels{},
		&types.MasteryPathAction{Action: " continue ", PathID: " " + design.ID + " "})
	require.NoError(t, err)
	call = theRuling(t, opening)
	require.Equal(t, tools.ToolMasteryDesignPath, call.Name)
	require.Equal(t, masteryRouteCallID("turn-2"), call.ID)
	require.Equal(t, map[string]any{"action": "continue", "continue_route": true, "path_id": design.ID}, call.Args)
	require.True(t, call.Result.Success)
	require.Equal(t, mastery.DisplayTypeMasteryRoute, call.Result.Data["display_type"])
	card, ok := call.Result.Data[mastery.RouteCardKey].(*types.MasteryPathDesign)
	require.True(t, ok)
	require.Equal(t, "path-2", card.ID)
	require.Equal(t, lineSlugs(20, 20), taughtPages(card), "the next stretch of the same program")
	require.Equal(t, &types.MasteryContinuation{
		FromPathID: design.ID, FromName: "The opening", CoveredPages: 20,
	}, card.Continuation)
	require.Equal(t, mastery.ContinueSeed, opening.Seed)
	require.True(t, opening.FromCard, "the card asked: the tutor designs nothing more in this turn")
	require.Contains(t, opening.Snapshot, `"path_id":"path-2"`, "the tutor opens on the route that goes on")

	// With nothing left after the routes: the card says so, and nothing is
	// made and nothing is asked.
	learning.graph = &mastery.LearningGraph{}
	opening, err = f.service.OpenTurn(ctx, 7, "s1", "turn-3", nil, nil, types.MasteryModels{},
		&types.MasteryPathAction{Action: types.MasteryPathActionContinue, PathID: card.ID})
	require.NoError(t, err)
	call = theRuling(t, opening)
	require.False(t, call.Result.Success)
	require.Equal(t, mastery.DesignNothingToContinue,
		call.Result.Data[mastery.RouteFailureKey].(map[string]any)["reason"])
	require.Contains(t, call.Result.Output, "nothing is left to design from")
	require.Equal(t, mastery.ActionFailedSeed, opening.Seed)
	require.Len(t, f.model.requests, 3, "nothing is put to a model with no page to go on to")
	paths, err := f.service.ListPaths(ctx, 7, "learner")
	require.NoError(t, err)
	require.Len(t, paths, 2)
}

// A route that goes on from the card is a route of its own, and the session
// moves to it: the tutor's turn opens on that route. Read where the turn
// opened, the tutor would be told of the route before as the one on the
// card, with its next objective to teach.
func TestMasteryOpenTurnReadsTheRouteTheCardMovedTo(t *testing.T) {
	f := newBuildFixture(t)
	f.withLearning(lineLearning(60))
	ctx := englishContext()
	f.model.replies = openingReplies()
	first, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "the whole book", Materials: theBase(),
	})
	require.NoError(t, err)
	started, err := f.service.ConfirmPath(ctx, 7, "", "s1")
	require.NoError(t, err)
	require.Equal(t, first.ID, started.ID)

	opening, err := f.service.OpenTurn(ctx, 7, "s1", "turn-1", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Contains(t, opening.Snapshot, `"path_id":"`+first.ID+`","path_name":`)
	require.Contains(t, opening.Snapshot, `"status":"active"`, "the route being studied is the one the turn opens on")

	f.model.replies = append(f.model.replies, `{"name":"Going on","description":"What comes next."}`)
	opening, err = f.service.OpenTurn(ctx, 7, "s1", "turn-2", nil, nil, types.MasteryModels{},
		&types.MasteryPathAction{Action: types.MasteryPathActionContinue, PathID: first.ID})
	require.NoError(t, err)
	call := theRuling(t, opening)
	require.True(t, call.Result.Success, call.Result.Output)
	card, ok := call.Result.Data[mastery.RouteCardKey].(*types.MasteryPathDesign)
	require.True(t, ok)
	require.NotEqual(t, first.ID, card.ID, "a route that goes on is a route of its own")
	require.Contains(t, opening.Snapshot, `"path_id":"`+card.ID+`"`, "the tutor reads the route the card moved the session to")
	require.Contains(t, opening.Snapshot, `"status":"draft"`, "it awaits the learner's confirmation")
	require.NotContains(t, opening.Snapshot, `"path_id":"`+first.ID+`"`)
	kept, err := f.service.GetPath(ctx, 7, "learner", first.ID)
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathActive, kept.Status, "the route before stands as it was")
}

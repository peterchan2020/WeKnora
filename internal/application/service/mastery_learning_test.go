package service

// A route cut from a knowledge base's learning graph: what the model is asked
// of, what the card reads, and when a route falls back to being designed from
// the wiki's skeleton as before.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// algebraGraph is the fixture's wiki as a learning graph: four pages of
// algebra, each needing the one before it, and three of analysis standing on
// their own. Dimension is on the wiki and is not something to learn.
func algebraGraph() *mastery.LearningGraph {
	page := func(slug, title, summary string, order int, ideas ...mastery.LearningIdea) *mastery.LearningPage {
		return &mastery.LearningPage{
			Slug: slug, Title: title, Summary: summary, Order: order, Version: 1, Teachable: true, Ideas: ideas,
		}
	}
	idea := func(name string, kind mastery.KnowledgeType) mastery.LearningIdea {
		return mastery.LearningIdea{ID: "k1", Name: name, Type: kind}
	}
	needs := func(source, target, why string, weight float64) mastery.LearningRelation {
		return mastery.LearningRelation{
			Source: source, Target: target, Relation: mastery.RelationRequires, Weight: weight, Rationale: why,
		}
	}
	dimension := page("algebra-3", "Dimension", "", 3)
	dimension.Teachable = false
	return &mastery.LearningGraph{
		Pages: []*mastery.LearningPage{
			page("algebra-0", "Vector spaces", "What a vector space is", 0,
				idea("Vector space axioms", mastery.KnowledgeConcept), idea("Subspaces", mastery.KnowledgeConcept)),
			page("algebra-2", "Basis", "What a basis is", 2,
				idea("Linear independence", mastery.KnowledgeConcept), idea("Coordinates", mastery.KnowledgeProcedure)),
			page("algebra-1", "Linear maps", "What a linear map does", 1,
				idea("Kernel and image", mastery.KnowledgeConcept), idea("Rank", mastery.KnowledgeMemory)),
			dimension,
			page("algebra-4", "Eigenvalues", "What an eigenvalue is", 4,
				idea("Characteristic polynomial", mastery.KnowledgeProcedure),
				idea("Diagonalisation", mastery.KnowledgeProcedure)),
			page("calculus-0", "Limits", "What a limit is", 5, idea("Epsilon and delta", mastery.KnowledgeConcept)),
			page("calculus-1", "Continuity", "What continuity is", 6,
				idea("Continuous functions", mastery.KnowledgeConcept)),
			page("calculus-2", "Derivatives", "What a derivative is", 7,
				idea("Difference quotients", mastery.KnowledgeProcedure)),
		},
		Relations: []mastery.LearningRelation{
			needs("algebra-2", "algebra-0", "A basis is a set of vectors in a space", 0.9),
			needs("algebra-1", "algebra-2", "A map is read through the basis it sends", 0.8),
			needs("algebra-4", "algebra-1", "Eigenvalues are of a linear map", 0.9),
			needs("calculus-1", "calculus-0", "Continuity is defined through limits", 0.9),
			needs("calculus-2", "calculus-1", "A derivative is a limit of a continuous quotient", 0.7),
		},
	}
}

// chosenTargets is the reply that puts the goal on the eigenvalues page.
const chosenTargets = `{"targets":["algebra-4"]}`

// algebraNaming names the route to the eigenvalues and its five modules: the
// four of the algebra mainline, then the one the analysis pages close with.
const algebraNaming = `{"name":"From vectors to eigenvalues","description":"Linear algebra from vector spaces to diagonalisation.","modules":[
	{"name":"Vector spaces","objective":"Recognise a vector space and its subspaces"},
	{"name":"Bases","objective":"Judge independence and read coordinates"},
	{"name":"Linear maps","objective":"Compute the kernel, image and rank of a map"},
	{"name":"Eigenvalues","objective":"Find a matrix's eigenvalues and diagonalise it"},
	{"name":"Limits to derivatives","objective":"Say what a limit, continuity and a derivative are"}]}`

// fakeMasteryLearning is the learning graph of the fixture's knowledge base.
type fakeMasteryLearning struct {
	interfaces.WikiLearningGraphService
	graph *mastery.LearningGraph
	// current is whether the graph was built from the pages as they stand.
	current bool
	// fail refuses to read the graph; routed is the graph a route is cut from
	// when it is not the one read — one built before the pages changed — and
	// standing how it stands beyond that, "" for a graph that stands as built.
	fail     error
	routed   *mastery.LearningGraph
	standing string
	// found is what the wiki's search finds on a goal, best first.
	found []string
	// reads, routings and searches count the calls; limit is what the last
	// search was asked for.
	reads, routings, searches int
	limit                     int
}

func (f *fakeMasteryLearning) Graph(_ context.Context, kbID string) (*mastery.LearningGraph, bool, error) {
	f.reads++
	if f.fail != nil {
		return nil, false, f.fail
	}
	return f.graph, f.current, nil
}

// RouteGraph is the graph a route is cut from, as the fixture stands: nothing
// is built or waited for.
func (f *fakeMasteryLearning) RouteGraph(_ context.Context, _ string) (*mastery.LearningGraph, string, error) {
	f.routings++
	if f.fail != nil {
		return nil, "", f.fail
	}
	standing := f.standing
	if standing == "" && f.graph != nil && !f.current {
		standing = types.MasteryLearningGraphStale
	}
	if f.routed != nil {
		return f.routed, standing, nil
	}
	return f.graph, standing, nil
}

func (f *fakeMasteryLearning) Candidates(_ context.Context, _, _ string, _ *mastery.LearningGraph,
	limit int,
) ([]string, error) {
	f.searches++
	f.limit = limit
	return f.found, nil
}

// withLearning gives the fixture's knowledge base a learning graph, built from
// the pages as they stand, read through a fake.
func (f *buildFixture) withLearning(graph *mastery.LearningGraph) *fakeMasteryLearning {
	learning := &fakeMasteryLearning{graph: graph, current: true}
	f.service.learning = learning
	return learning
}

// eigenvaluesRoute is the route to the eigenvalues as its card reads it: five
// modules in learning order — a module to each stop of the algebra mainline,
// then the analysis pages, the rest of the wiki, in one — every objective of a
// page gated on the objectives of the page that page needs first, and asking
// what its page is in the program: mastery on the mainline, no more than a
// hearing on the rest.
func eigenvaluesRoute() []types.MasteryModuleView {
	pageRef := func(slug, title string) types.MasteryPageRef {
		return types.MasteryPageRef{Slug: slug, Title: title}
	}
	objective := func(module, index, slug, title, name, kind string, needs ...string,
	) types.MasteryObjectiveView {
		return types.MasteryObjectiveView{
			ID: "path-1_m" + module + "_kp" + index, Name: name, Type: kind,
			Prerequisites: append([]string(nil), needs...),
			Page:          &types.MasteryObjectivePage{Slug: slug, Title: title, Idea: name},
		}
	}
	required := func(requirement, module, index, slug, title, name, kind string, needs ...string,
	) types.MasteryObjectiveView {
		shown := objective(module, index, slug, title, name, kind, needs...)
		shown.Requirement = requirement
		return shown
	}
	spaces := []string{"path-1_m0_kp0", "path-1_m0_kp1"}
	limits := []string{"path-1_m4_kp0"}
	continuity := []string{"path-1_m4_kp1"}
	return []types.MasteryModuleView{
		{
			ID: "path-1_m0", Name: "Vector spaces", Order: 0, Layer: 0,
			Objective: "Recognise a vector space and its subspaces",
			Pages:     []types.MasteryPageRef{pageRef("algebra-0", "Vector spaces")},
			KnowledgePoints: []types.MasteryObjectiveView{
				objective("0", "0", "algebra-0", "Vector spaces", "Vector space axioms", "concept"),
				objective("0", "1", "algebra-0", "Vector spaces", "Subspaces", "concept"),
			},
		},
		{
			ID: "path-1_m1", Name: "Bases", Order: 1, Layer: 1,
			Objective: "Judge independence and read coordinates",
			Pages:     []types.MasteryPageRef{pageRef("algebra-2", "Basis")},
			KnowledgePoints: []types.MasteryObjectiveView{
				objective("1", "0", "algebra-2", "Basis", "Linear independence", "concept", spaces...),
				objective("1", "1", "algebra-2", "Basis", "Coordinates", "procedure", spaces...),
			},
		},
		{
			ID: "path-1_m2", Name: "Linear maps", Order: 2, Layer: 2,
			Objective: "Compute the kernel, image and rank of a map",
			Pages:     []types.MasteryPageRef{pageRef("algebra-1", "Linear maps")},
			KnowledgePoints: []types.MasteryObjectiveView{
				objective("2", "0", "algebra-1", "Linear maps", "Kernel and image", "concept",
					"path-1_m1_kp0", "path-1_m1_kp1"),
				objective("2", "1", "algebra-1", "Linear maps", "Rank", "memory", "path-1_m1_kp0", "path-1_m1_kp1"),
			},
		},
		{
			ID: "path-1_m3", Name: "Eigenvalues", Order: 3, Layer: 3,
			Objective: "Find a matrix's eigenvalues and diagonalise it",
			Pages:     []types.MasteryPageRef{pageRef("algebra-4", "Eigenvalues")},
			KnowledgePoints: []types.MasteryObjectiveView{
				objective("3", "0", "algebra-4", "Eigenvalues", "Characteristic polynomial", "procedure",
					"path-1_m2_kp0", "path-1_m2_kp1"),
				objective("3", "1", "algebra-4", "Eigenvalues", "Diagonalisation", "procedure",
					"path-1_m2_kp0", "path-1_m2_kp1"),
			},
		},
		{
			ID: "path-1_m4", Name: "Limits to derivatives", Order: 4, Layer: 0,
			Objective: "Say what a limit, continuity and a derivative are",
			Pages: []types.MasteryPageRef{pageRef("calculus-0", "Limits"), pageRef("calculus-1", "Continuity"),
				pageRef("calculus-2", "Derivatives")},
			KnowledgePoints: []types.MasteryObjectiveView{
				required("familiar", "4", "0", "calculus-0", "Limits", "Epsilon and delta", "concept"),
				required("familiar", "4", "1", "calculus-1", "Continuity", "Continuous functions", "concept", limits...),
				required("familiar", "4", "2", "calculus-2", "Derivatives", "Difference quotients", "procedure",
					continuity...),
			},
		},
	}
}

// eigenwaysRoute is what the route to the eigenvalues was cut for: the stops
// of the mainline it reaches are where it is going, the analysis pages it
// carries are the rest of the wiki, and the path leads to the eigenvalues.
func eigenwaysRoute() *types.MasteryLearningRoute {
	pageRef := func(slug, title string) types.MasteryPageRef {
		return types.MasteryPageRef{Slug: slug, Title: title}
	}
	return &types.MasteryLearningRoute{
		Targets: []types.MasteryPageRef{
			pageRef("algebra-0", "Vector spaces"), pageRef("algebra-2", "Basis"),
			pageRef("algebra-1", "Linear maps"), pageRef("algebra-4", "Eigenvalues"),
		},
		Layers: map[string]int{
			"algebra-0": 0, "algebra-2": 1, "algebra-1": 2, "algebra-4": 3,
			"calculus-0": 0, "calculus-1": 1, "calculus-2": 2,
		},
		Relations: []types.MasteryPageRelation{
			{Source: "algebra-2", Target: "algebra-0", Rationale: "A basis is a set of vectors in a space"},
			{Source: "algebra-1", Target: "algebra-2", Rationale: "A map is read through the basis it sends"},
			{Source: "algebra-4", Target: "algebra-1", Rationale: "Eigenvalues are of a linear map"},
			{Source: "calculus-1", Target: "calculus-0", Rationale: "Continuity is defined through limits"},
			{Source: "calculus-2", Target: "calculus-1", Rationale: "A derivative is a limit of a continuous quotient"},
		},
		Omitted: []types.MasteryPageRef{},
		LeadsTo: "Eigenvalues",
		Stops: []types.MasteryPageRef{
			pageRef("algebra-0", "Vector spaces"), pageRef("algebra-2", "Basis"),
			pageRef("algebra-1", "Linear maps"), pageRef("algebra-4", "Eigenvalues"),
		},
	}
}

// A knowledge base whose wiki has a learning graph has its route cut from the
// graph. The model is asked two things — which pages the goal is met by, with
// what the wiki's search found first among the pages shown, and what the route
// and its modules are called — and nothing else: what comes first, the order,
// the modules and the objectives are read off the graph.
func TestMasteryServiceDesignPathCutsARouteFromTheLearningGraph(t *testing.T) {
	f := newBuildFixture(t)
	learning := f.withLearning(algebraGraph())
	learning.found = []string{"algebra-4", "algebra-3", "unheard-of"}
	f.model.replies = []string{chosenTargets, algebraNaming}
	ctx := englishContext()

	design, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(),
	})
	require.NoError(t, err)

	// Two questions, and no third.
	require.Len(t, f.model.requests, 2)
	asked, named := f.model.requests[0], f.model.requests[1]
	require.Equal(t, []chat.Message{{Role: "user", Content: asked.messages[0].Content}}, asked.messages)
	targets := asked.messages[0].Content
	require.True(t, strings.HasPrefix(targets, "A learner wants to start a mastery route."), "asked in English")
	require.Contains(t, targets, `"goal":"Diagonalise a matrix"`)
	require.Contains(t, targets, `"request":""`, "a first design asks for no change")
	require.Less(t, strings.Index(targets, `"slug":"algebra-4"`), strings.Index(targets, `"slug":"algebra-0"`),
		"what the search found is shown first")
	require.Contains(t, targets, `"slug":"calculus-2"`, "the other pages follow in the material's order")
	require.NotContains(t, targets, "algebra-3", "a page that is not something to learn is not shown")
	require.Equal(t, masteryLearningCandidates, learning.limit)
	require.Equal(t, 0.3, asked.options.Temperature)
	require.Equal(t, masteryOutlineTokens, asked.options.MaxTokens)
	require.Equal(t, []chat.Message{{Role: "user", Content: named.messages[0].Content}}, named.messages)
	require.Contains(t, named.messages[0].Content, "<route>\n"+`{"goal":"Diagonalise a matrix","modules":[{"pages":["Vector spaces"]},`+
		`{"pages":["Basis"]},{"pages":["Linear maps"]},{"pages":["Eigenvalues"]},{"pages":["Limits","Continuity","Derivatives"]}]}`+
		"\n</route>")
	// Nothing else is read of the wiki: its pages are the material.
	require.Empty(t, f.wiki.requests, "the wiki's skeleton is not read")
	require.Empty(t, f.base.searches, "nothing is retrieved for a route from the pages")
	require.Equal(t, 1, learning.routings, "the graph is read for the route once, and built nowhere")

	// The card: a draft named as the model named the route, its modules in
	// learning order, each objective pointing at the page and the idea of it
	// that it is.
	view := design.MasteryPathView
	require.Equal(t, "path-1", view.ID)
	require.Equal(t, types.MasteryPathDraft, view.Status)
	require.Equal(t, "kb-1", view.KnowledgeBaseID)
	require.Equal(t, "From vectors to eigenvalues", view.Name, "an unnamed route takes the name the model gave it")
	require.Equal(t, "Diagonalise a matrix", view.Goal)
	require.Equal(t, "Linear algebra from vector spaces to diagonalisation.", view.Description)
	require.Equal(t, []types.MasterySource{
		{Kind: types.MasterySourceKnowledgeBase, ID: "kb-1", Label: "Linear algebra notes"},
	}, view.Sources)
	require.Equal(t, eigenvaluesRoute(), view.Modules)
	require.Equal(t, eigenwaysRoute(), design.Learning)
	require.Empty(t, design.LearningGraph, "the graph was up to date with the pages")
	require.Empty(t, design.UnplacedThemes, "a route from the pages places every page it is cut from")
	require.Nil(t, design.Coverage, "no document was shown to the route")
	require.Empty(t, design.DiscardedModules)

	// The session is on the draft, and what the tutor reads of the draft says
	// which page each objective teaches.
	binding, err := f.service.SessionPath(ctx, 7, "s1")
	require.NoError(t, err)
	require.Equal(t, "path-1", binding.PathID)
	outcome, err := f.service.Status(ctx, 7, design.ID, mastery.StatusOptions{SessionID: "s1"})
	require.NoError(t, err)
	status := payloadOf(t, outcome, "mastery_status")
	require.Equal(t, "draft", status["status"])
	route, ok := status["route"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, route, 5)
	require.Equal(t, map[string]any{
		"name": "Linear maps", "objective": "Compute the kernel, image and rank of a map",
		"knowledge_points": []map[string]any{
			{"name": "Kernel and image", "type": "concept", "page": map[string]any{
				"slug": "algebra-1", "title": "Linear maps", "idea": "Kernel and image"}},
			{"name": "Rank", "type": "memory", "page": map[string]any{
				"slug": "algebra-1", "title": "Linear maps", "idea": "Rank"}},
		},
	}, route[2])

	// The aggregate the tutor works on: gated on the objectives of the pages
	// each page needs first, and opening on the first page of the material.
	progress, err := f.service.LoadState(ctx, 7, "path-1")
	require.NoError(t, err)
	require.True(t, progress.PrerequisiteGating)
	require.Equal(t, "path-1_m0", progress.CurrentModuleID)
	require.Equal(t, &mastery.PageRef{Slug: "algebra-4", Title: "Eigenvalues", Idea: "Diagonalisation"},
		progress.Modules[3].KnowledgePoints[1].Page)

	// Started, the first step is the first idea of the first page, on its page.
	started, err := f.service.ConfirmPath(ctx, 7, "learner", "s1")
	require.NoError(t, err)
	require.Equal(t, "Linear algebra from vector spaces to diagonalisation.", started.Description)
	outcome, err = f.service.Status(ctx, 7, design.ID, mastery.StatusOptions{SessionID: "s1"})
	require.NoError(t, err)
	status = payloadOf(t, outcome, "mastery_status")
	next, ok := status["next"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "path-1_m0_kp0", next["knowledge_point_id"])
	require.Equal(t, map[string]any{"slug": "algebra-0", "title": "Vector spaces", "idea": "Vector space axioms"},
		next["page"])
	require.NotContains(t, next, "unblocks", "nothing is gone back to on a route just started")
}

// A draft built on a knowledge base from outside a conversation is cut from
// its learning graph the same way, asked in the learner's language.
func TestMasteryServiceDraftPathCutsFromTheLearningGraph(t *testing.T) {
	f := newBuildFixture(t)
	learning := f.withLearning(algebraGraph())
	learning.found = []string{"algebra-4"}
	f.language, f.model.replies = "zh-CN", []string{chosenTargets, algebraNaming}

	design, err := f.draft("", "把矩阵对角化")
	require.NoError(t, err)
	require.Len(t, f.model.requests, 2)
	require.True(t, strings.HasPrefix(f.model.requests[0].messages[0].Content, "学习者想开始一条精通路线"),
		"asked in the learner's language")
	require.Contains(t, f.model.requests[0].messages[0].Content, `"goal":"把矩阵对角化"`)
	require.True(t, strings.HasPrefix(f.model.requests[1].messages[0].Content, "下面是一条精通路线"))
	require.Equal(t, "From vectors to eigenvalues", design.Name)
	require.Equal(t, eigenvaluesRoute(), design.Modules)
	require.Equal(t, eigenwaysRoute(), design.Learning)
}

// A route is designed from the wiki's skeleton — as before there was a
// learning graph — whenever one cannot be cut from the graph: another base or
// a file is bound beside the one, the wiki holds no page to learn, or the graph
// cannot be read. Nothing is waited for, and nothing is built; the card is told
// of the graph only when a build is writing one there is nothing of yet.
func TestMasteryServiceDesignPathFallsBackToTheSkeleton(t *testing.T) {
	f := newBuildFixture(t)
	learning := f.withLearning(algebraGraph())
	ctx := englishContext()
	design := func(session string, materials *types.MasteryMaterials) (*types.MasteryPathDesign, error) {
		f.model.requests = nil
		return f.service.DesignPath(ctx, 7, "learner", session,
			types.MasteryDesignRequest{Goal: "Diagonalise a matrix", Materials: materials})
	}
	skeleton := func(session string, materials *types.MasteryMaterials) *types.MasteryPathDesign {
		t.Helper()
		design, err := design(session, materials)
		require.NoError(t, err)
		require.Len(t, f.model.requests, 1, "asked for a route once, as before")
		require.Contains(t, f.model.requests[0].messages[0].Content, "curriculum architect")
		require.Nil(t, design.Learning)
		require.Empty(t, design.LearningGraph)
		require.Len(t, design.Modules, 3)
		return design
	}

	// No graph built from this wiki, and none being written: the skeleton is
	// read instead, at once, and the card is told nothing of a graph.
	learning.graph = nil
	f.model.replies = []string{designedRoute}
	skeleton("s1", theBase())
	require.Len(t, f.wiki.requests, 1, "the wiki's skeleton is read instead")

	// The graph cannot be read.
	learning.graph, learning.fail = algebraGraph(), errors.New("the wiki is away")
	f.model.replies = []string{designedRoute}
	skeleton("s2", theBase())
	learning.fail = nil

	// Another base beside the first: the graph of neither is the route.
	f.base.others = map[string]*types.KnowledgeBase{
		"kb-2": {ID: "kb-2", TenantID: 7, Name: "Analysis notes"},
	}
	routings := learning.routings
	f.model.replies = []string{designedRoute}
	skeleton("s3", &types.MasteryMaterials{KnowledgeBaseIDs: []string{"kb-1", "kb-2"}})
	require.Equal(t, routings, learning.routings, "a route was cut from a learning graph")

	// A file beside the base, and a document named on its own.
	f.base.others = nil
	f.model.replies = []string{designedRoute}
	skeleton("s4", &types.MasteryMaterials{
		KnowledgeBaseIDs: []string{"kb-1"},
		Attachments:      []types.MasteryText{{Name: "notes.pdf", Content: "Eigenvalues come first."}},
	})
	f.library.named = []*types.Knowledge{{ID: "doc-1", Title: "Lecture 1", KnowledgeBaseID: "kb-1"}}
	f.model.replies = []string{designedRoute}
	skeleton("s5", &types.MasteryMaterials{KnowledgeIDs: []string{"doc-1"}})
	require.Equal(t, routings, learning.routings)
	f.library.named = nil

	// No page of the graph there to cut from yet, a build writing it: designed
	// from the skeleton all the same, and the card says a graph is being built.
	learning.graph, learning.standing = nil, types.MasteryLearningGraphPending
	f.model.replies = []string{designedRoute}
	pending, err := design("s6", theBase())
	require.NoError(t, err)
	require.Len(t, f.model.requests, 1)
	require.Contains(t, f.model.requests[0].messages[0].Content, "curriculum architect")
	require.Nil(t, pending.Learning)
	require.Equal(t, types.MasteryLearningGraphPending, pending.LearningGraph)
	require.Equal(t, 0, learning.searches, "no page is searched for a goal put to no graph")
}

// A graph built before the pages changed designs the route as it was built —
// the route is not held up by the build, nothing is asked of the pages again —
// and the card says so.
func TestMasteryServiceDesignPathCutsFromAGraphBehindThePages(t *testing.T) {
	f := newBuildFixture(t)
	learning := f.withLearning(algebraGraph())
	learning.current, learning.found = false, []string{"algebra-4"}
	f.model.replies = []string{chosenTargets, algebraNaming}

	design, err := f.service.DesignPath(context.Background(), 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(),
	})
	require.NoError(t, err)
	require.Len(t, f.model.requests, 2, "asked which pages, and what they are called")
	require.Equal(t, 1, learning.searches)
	require.Equal(t, 1, learning.routings, "the graph was read for the route once, and waited for nowhere")
	require.Equal(t, eigenvaluesRoute(), design.Modules)
	require.Equal(t, eigenwaysRoute(), design.Learning)
	require.Equal(t, types.MasteryLearningGraphStale, design.LearningGraph)
	progress, err := f.service.LoadState(context.Background(), 7, design.ID)
	require.NoError(t, err)
	require.True(t, progress.PrerequisiteGating)
}

// A change the learner asks for on a route cut from the graph puts the goal to
// the model again, told what was asked and shown the route it is changing in
// place, and replaces the draft's route with what comes of it: the same draft,
// its own pages free to be picked again and the whole wiki beyond them to pick
// from. A change the graph cannot answer is designed from the skeleton, shown
// the route it is changing, and nothing is gated any more.
func TestMasteryServiceDesignPathRevisesAGraphRouteInPlace(t *testing.T) {
	f := newBuildFixture(t)
	learning := f.withLearning(algebraGraph())
	learning.found = []string{"algebra-4"}
	ctx := englishContext()
	f.model.replies = []string{chosenTargets, algebraNaming}
	first, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(),
	})
	require.NoError(t, err)

	// The learner wants limits on the route too: Limits is now one of the pages
	// the route is for, learned for the sake of none — it asks to be made sense
	// of, where what nothing asks for stays at a hearing.
	f.model.replies = append(f.model.replies, `{"targets":["algebra-4","calculus-0"]}`, `{"modules":[
		{"name":"Vector spaces","objective":"Recognise a vector space and its subspaces"},
		{"name":"Bases","objective":"Judge independence and read coordinates"},
		{"name":"Linear maps","objective":"Compute the kernel, image and rank of a map"},
		{"name":"Eigenvalues","objective":"Find a matrix's eigenvalues and diagonalise it"},
		{"name":"Limits to derivatives","objective":"Say what a limit, continuity and a derivative are"}]}`)
	second, err := f.service.DesignPath(ctx, 7, "learner", "s1",
		types.MasteryDesignRequest{Instructions: " 也讲讲极限 "})
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID, "a revision is the same draft")
	require.Equal(t, first.Name, second.Name, "and keeps its name")
	require.Equal(t, "Diagonalise a matrix", second.Goal)
	require.Equal(t, types.MasteryPathDraft, second.Status)
	require.Greater(t, second.Revision, first.Revision)
	require.Len(t, f.model.requests, 4)
	asked := f.model.requests[2].messages[0].Content
	require.Contains(t, asked, `"request":"也讲讲极限"`, "the change is put to the model in the learner's words")
	require.Contains(t, asked, "This is a revision")
	require.Contains(t, asked, "changed in place", "the draft is shown as the route being changed")
	require.Contains(t, asked, `"current_targets":["algebra-4"]`,
		"the model is told where the route leads, to keep it unless asked for another")
	require.Len(t, second.Modules, 5)
	require.Equal(t, []types.MasteryPageRef{{Slug: "algebra-0", Title: "Vector spaces"}}, second.Modules[0].Pages)
	require.Equal(t, []types.MasteryPageRef{
		{Slug: "calculus-0", Title: "Limits"}, {Slug: "calculus-1", Title: "Continuity"},
		{Slug: "calculus-2", Title: "Derivatives"},
	}, second.Modules[4].Pages, "the limits the learner asked for close the route with the rest of the wiki")
	require.Equal(t, "understand", second.Modules[4].KnowledgePoints[0].Requirement,
		"a page the route is for asks to be made sense of")
	require.Equal(t, "familiar", second.Modules[4].KnowledgePoints[2].Requirement,
		"what nothing asked for is the rest of the wiki")
	require.Equal(t, []types.MasteryPageRef{
		{Slug: "algebra-0", Title: "Vector spaces"}, {Slug: "algebra-2", Title: "Basis"},
		{Slug: "algebra-1", Title: "Linear maps"}, {Slug: "algebra-4", Title: "Eigenvalues"},
		{Slug: "calculus-0", Title: "Limits"},
	}, second.Learning.Targets, "the stops of the mainline, and the page the learner asked for")
	progress, err := f.service.LoadState(ctx, 7, first.ID)
	require.NoError(t, err)
	require.True(t, progress.PrerequisiteGating)
	require.Equal(t, &mastery.RoutePlan{Targets: []string{"algebra-4", "calculus-0"}, Goal: "algebra-4"},
		progress.RoutePlan, "a revised route is cut for a program of its own, kept with the path")
	paths, err := f.service.ListPaths(ctx, 7, "learner")
	require.NoError(t, err)
	require.Len(t, paths, 1, "a revision is not another path")

	// The wiki loses its pages to learn: the change is designed from the
	// skeleton, shown the route on the card — pages and all.
	learning.graph = nil
	f.model.replies = append(f.model.replies, designedRoute)
	third, err := f.service.DesignPath(ctx, 7, "learner", "s1",
		types.MasteryDesignRequest{Instructions: "Add practice questions"})
	require.NoError(t, err)
	require.Equal(t, first.ID, third.ID)
	require.Len(t, f.model.requests, 5)
	shown := f.model.requests[4].messages[1].Content
	require.Contains(t, shown, "<previous_route>")
	require.Contains(t, shown, "Add practice questions")
	require.Contains(t, shown, `"page":{"idea":"Diagonalisation","slug":"algebra-4","title":"Eigenvalues"}`,
		"the route a change is shown names the pages it teaches")
	require.Len(t, third.Modules, 3)
	require.Nil(t, third.Learning)
	require.Empty(t, third.LearningGraph)
	progress, err = f.service.LoadState(ctx, 7, first.ID)
	require.NoError(t, err)
	require.False(t, progress.PrerequisiteGating, "a route from the skeleton gates nothing")
}

// A change to a draft that names no other destination — a page the learner
// does not need, say — keeps where the route leads: the model is told the
// pages the route is for, and where its answer names none others, the plan
// the next route is cut for is the one this route was cut for.
func TestMasteryServiceDesignPathKeepsWhereAChangedRouteLeads(t *testing.T) {
	f := newBuildFixture(t)
	learning := f.withLearning(algebraGraph())
	learning.found = []string{"algebra-4"}
	ctx := englishContext()
	f.model.replies = []string{chosenTargets, algebraNaming}
	first, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Diagonalise a matrix", Materials: theBase(),
	})
	require.NoError(t, err)
	before, err := f.service.LoadState(ctx, 7, first.ID)
	require.NoError(t, err)

	f.model.replies = append(f.model.replies, `{"targets":[]}`, algebraNaming)
	second, err := f.service.DesignPath(ctx, 7, "learner", "s1",
		types.MasteryDesignRequest{Instructions: "Fewer practice questions, otherwise the same"})
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID, "the change is the same draft")
	asked := f.model.requests[2].messages[0].Content
	for _, slug := range before.RoutePlan.Targets {
		require.Contains(t, asked, `"slug":"`+slug+`"`, "the model is told where the route leads")
	}
	require.Contains(t, asked, "return exactly those in targets")
	after, err := f.service.LoadState(ctx, 7, first.ID)
	require.NoError(t, err)
	require.Equal(t, before.RoutePlan, after.RoutePlan, "the route still leads where it did")
	require.Equal(t, modulePages(first.Modules), modulePages(second.Modules), "and teaches the same pages")
}

// modulePages is the pages of each module of a route, by slug.
func modulePages(modules []types.MasteryModuleView) [][]string {
	pages := make([][]string, 0, len(modules))
	for _, module := range modules {
		slugs := []string{}
		for _, page := range module.Pages {
			slugs = append(slugs, page.Slug)
		}
		pages = append(pages, slugs)
	}
	return pages
}

// textbookSlug, textbookTitle and textbookIdea are the page at index — from
// zero — of a wiki that is one textbook.
func textbookSlug(index int) string  { return fmt.Sprintf("p%02d", index+1) }
func textbookTitle(index int) string { return fmt.Sprintf("Page %d", index+1) }
func textbookIdea(index int) string  { return fmt.Sprintf("Idea %d", index+1) }

// textbookGraph is the fixture's wiki as one textbook: fourteen pages in a row,
// each needing the one before it, and each with one idea to learn.
func textbookGraph() *mastery.LearningGraph {
	pages := make([]*mastery.LearningPage, 0, 14)
	relations := []mastery.LearningRelation{}
	for index := 0; index < 14; index++ {
		pages = append(pages, &mastery.LearningPage{
			Slug: textbookSlug(index), Title: textbookTitle(index), Order: index, Version: 1, Teachable: true,
			Ideas: []mastery.LearningIdea{{ID: "k1", Name: textbookIdea(index), Type: mastery.KnowledgeConcept}},
		})
		if index > 0 {
			relations = append(relations, mastery.LearningRelation{
				Source: textbookSlug(index), Target: textbookSlug(index - 1),
				Relation: mastery.RelationRequires, Weight: 0.9,
			})
		}
	}
	return &mastery.LearningGraph{Pages: pages, Relations: relations}
}

// textbookNaming is what the textbook's route is called and its two milestones
// are said to be done by. A milestone's name is the title of the stop it ends
// with, already settled: only the goals are the model's.
const textbookNaming = `{"name":"The whole book","description":"From the first page to the last.","milestones":[
	{"name":"Starting","goal":"Say what the book is about"},
	{"name":"The system","goal":"Boot the system it built"}]}`

// textbookAsk is the model a whole textbook's route is planned with, answering
// from what each prompt asks: the goal is put on every page, and the route and
// its milestones are named as textbookNaming says. Nothing else is asked of it:
// the series of each milestone are the engine's to cut.
func textbookAsk(prompt string) string {
	switch {
	case strings.Contains(prompt, "<stages>"):
		return textbookNaming
	}
	targets := make([]string, 0, 14)
	for index := 0; index < 14; index++ {
		targets = append(targets, textbookSlug(index))
	}
	return `{"targets":["` + strings.Join(targets, `","`) + `"]}`
}

// A goal that covers a great deal is planned the way a project is broken down,
// and the model is asked for nothing but names. The graph splits the route into
// milestones, each ending with a stop of the mainline and named after it — every
// page of a chain is a stop, titles that differ by a number alone being a topic
// each — and a model names the route and says what each milestone is done by,
// shown each milestone by the titles of its pages from the first, its own name
// already settled. The modules of each milestone are then cut from its pages in
// the order the program takes them, closing after every stop and before they
// would hold more than a module of ideas — every idea an objective, gated on
// the objectives of the page it needs first — and the pages name them.
func TestMasteryServiceDesignPathPlansALargeRouteByMilestones(t *testing.T) {
	f := newBuildFixture(t)
	f.withLearning(textbookGraph()).found = []string{"p14"}
	f.model.answer = textbookAsk
	ctx := englishContext()

	design, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "Learn the whole book", Materials: theBase(),
	})
	require.NoError(t, err)

	// The pages, and the naming: nothing else.
	require.Len(t, f.model.requests, 2)
	require.Contains(t, f.model.requests[0].messages[0].Content, `"targets":[`)
	naming := f.model.requests[1].messages[0].Content
	require.True(t, strings.HasPrefix(naming, "A learner wants a mastery route, and its scope is large."),
		"the naming is asked in English")
	require.Contains(t, naming, `"leads_to":"Page 14"`, "the naming is told where the path leads")
	require.Contains(t, naming, `"name":"Page 7","pages":7,"titles":["Page 1","Page 2","Page 3","Page 4","Page 5",`+
		`"Page 6","Page 7"]`, "the first milestone is named after the seventh page, the stop it ends with")
	require.Contains(t, naming, `"name":"Page 14","pages":7,"titles":["Page 8","Page 9","Page 10","Page 11",`+
		`"Page 12","Page 13","Page 14"]`, "the last ends with the page the path leads to")
	require.NotContains(t, naming, `"ideas"`, "the top level is coarse: no objective is arranged there")

	// The card: the model names the route; every module is of its milestone,
	// and climbs with it; a page is gated on the objective of the page it needs
	// first, across the milestones as within one.
	view := design.MasteryPathView
	require.Equal(t, "The whole book", view.Name)
	require.Equal(t, "From the first page to the last.", view.Description)
	// Every page is a stop of the mainline, a module of its own, and asks for
	// mastery.
	want := make([]types.MasteryModuleView, 0, 14)
	for page := 0; page < 14; page++ {
		knowledge := types.MasteryObjectiveView{
			ID: fmt.Sprintf("path-1_m%d_kp0", page), Name: textbookIdea(page),
			Type: string(mastery.KnowledgeConcept), Prerequisites: nil,
			Page: &types.MasteryObjectivePage{Slug: textbookSlug(page), Title: textbookTitle(page),
				Idea: textbookIdea(page)},
		}
		if page > 0 {
			knowledge.Prerequisites = []string{fmt.Sprintf("path-1_m%d_kp0", page-1)}
		}
		module := types.MasteryModuleView{
			ID: fmt.Sprintf("path-1_m%d", page), Name: textbookTitle(page), Order: page, Layer: page,
			Stage: "Page 7", StageGoal: "Say what the book is about",
			Pages:           []types.MasteryPageRef{{Slug: textbookSlug(page), Title: textbookTitle(page)}},
			KnowledgePoints: []types.MasteryObjectiveView{knowledge},
		}
		if page >= 7 {
			module.Stage, module.StageGoal = "Page 14", "Boot the system it built"
		}
		want = append(want, module)
	}
	require.Equal(t, want, view.Modules)
	require.Empty(t, design.LearningGraph, "the graph was up to date with the pages")

	// What it was cut from: every page on the route, the ground each stands on,
	// and what each needs first kept across the milestones; the route is going
	// to the last page, and every page of it is a stop of the mainline.
	targets := []types.MasteryPageRef{}
	layers := map[string]int{}
	for index := 0; index < 14; index++ {
		targets = append(targets, types.MasteryPageRef{Slug: textbookSlug(index), Title: textbookTitle(index)})
		layers[textbookSlug(index)] = index
	}
	require.Equal(t, targets, design.Learning.Targets)
	require.Equal(t, layers, design.Learning.Layers)
	require.Len(t, design.Learning.Relations, 13)
	require.Empty(t, design.Learning.Omitted)
	require.Equal(t, "Page 14", design.Learning.LeadsTo)
	require.Equal(t, targets, design.Learning.Stops, "every page of the chain is a stop of the mainline")

	// Kept with the path, as the tutor reads it: the modules under their
	// milestones, and what the routes of this program are cut for.
	progress, err := f.service.LoadState(ctx, 7, design.ID)
	require.NoError(t, err)
	require.Len(t, progress.Modules, 14)
	require.Equal(t, "Page 7", progress.Modules[0].Stage)
	require.Equal(t, "Say what the book is about", progress.Modules[0].StageGoal)
	require.Equal(t, "Page 7", progress.Modules[6].Stage)
	require.Equal(t, "Page 14", progress.Modules[7].Stage)
	require.Equal(t, "Boot the system it built", progress.Modules[7].StageGoal)
	require.Equal(t, "path-1_m0", progress.CurrentModuleID)
	routePlan := &mastery.RoutePlan{Goal: "p14"}
	for index := 0; index < 14; index++ {
		routePlan.Targets = append(routePlan.Targets, textbookSlug(index))
	}
	require.Equal(t, routePlan, progress.RoutePlan, "the program is kept, so the next stretch is cut from the same")
}

// The model's say is optional. A goal it cannot be asked about is put on what
// the search found; a route it cannot name is named after its pages, and after
// its goal; and where neither the model nor the search names a page, the route
// is designed from the skeleton.
func TestMasteryServiceDesignPathWithoutTheModelsAnswer(t *testing.T) {
	f := newBuildFixture(t)
	learning := f.withLearning(algebraGraph())
	learning.found = []string{"algebra-4"}
	ctx := englishContext()
	design := func(session string) (*types.MasteryPathDesign, error) {
		f.model.requests = nil
		return f.service.DesignPath(ctx, 7, "learner", session, types.MasteryDesignRequest{
			Goal: "Diagonalise a matrix", Materials: theBase(),
		})
	}
	// unreachable has the judge's model fail the calls named, by their number
	// from zero, as if it could not be reached. A failed call takes a reply's
	// place all the same.
	unreachable := func(down ...int) {
		f.model.down = map[int]bool{}
		for _, call := range down {
			f.model.down[call] = true
		}
	}

	// The goal cannot be put to the model: the page the search found stands for it.
	f.model.replies = []string{"", algebraNaming}
	unreachable(0)
	cut, err := design("s1")
	require.NoError(t, err)
	require.Len(t, f.model.requests, 2)
	require.Equal(t, eigenvaluesRoute(), cut.Modules)
	require.Equal(t, eigenwaysRoute(), cut.Learning)

	// The route cannot be named: its pages name the modules, and the goal the route.
	f.model.requests, f.model.replies = nil, []string{chosenTargets, ""}
	unreachable(1)
	cut, err = design("s2")
	require.NoError(t, err)
	require.Equal(t, mastery.ProvisionalName("Diagonalise a matrix"), cut.Name)
	require.Empty(t, cut.Description)
	require.Equal(t, []types.MasteryModuleView{
		{ID: "path-2_m0", Name: "Vector spaces", Order: 0, Layer: 0, Objective: "What a vector space is",
			Pages: []types.MasteryPageRef{{Slug: "algebra-0", Title: "Vector spaces"}}},
		{ID: "path-2_m1", Name: "Basis", Order: 1, Layer: 1, Objective: "What a basis is",
			Pages: []types.MasteryPageRef{{Slug: "algebra-2", Title: "Basis"}}},
		{ID: "path-2_m2", Name: "Linear maps", Order: 2, Layer: 2, Objective: "What a linear map does",
			Pages: []types.MasteryPageRef{{Slug: "algebra-1", Title: "Linear maps"}}},
		{ID: "path-2_m3", Name: "Eigenvalues", Order: 3, Layer: 3, Objective: "What an eigenvalue is",
			Pages: []types.MasteryPageRef{{Slug: "algebra-4", Title: "Eigenvalues"}}},
		{ID: "path-2_m4", Name: "Limits · Continuity · Derivatives", Order: 4, Layer: 0,
			Objective: "What a limit is",
			Pages: []types.MasteryPageRef{{Slug: "calculus-0", Title: "Limits"},
				{Slug: "calculus-1", Title: "Continuity"}, {Slug: "calculus-2", Title: "Derivatives"}}},
	}, withoutObjectives(cut.Modules))
	require.Len(t, cut.Modules[0].KnowledgePoints, 2)

	// A reply that is no answer is asked for again, without its reasoning;
	// with still none, the search's finding stands.
	f.model.requests, f.model.replies = nil, []string{"I cannot say.", "Still cannot.", algebraNaming}
	unreachable()
	cut, err = design("s3")
	require.NoError(t, err)
	require.Len(t, f.model.requests, 3)
	require.Nil(t, f.model.requests[0].options.Thinking)
	require.NotNil(t, f.model.requests[1].options.Thinking)
	require.False(t, *f.model.requests[1].options.Thinking)
	require.Equal(t, "path-3_m0", cut.Modules[0].ID)
	require.Equal(t, []types.MasteryPageRef{{Slug: "algebra-0", Title: "Vector spaces"}}, cut.Modules[0].Pages,
		"the page the search found is the route's")

	// Nothing found, and nothing answered: the skeleton designs the route.
	f.model.requests, f.model.replies = nil, []string{"", designedRoute}
	unreachable(0)
	learning.found = nil
	cut, err = design("s4")
	require.NoError(t, err)
	require.Len(t, f.model.requests, 2, "asked which pages once, then asked for a route")
	require.Contains(t, f.model.requests[1].messages[0].Content, "curriculum architect")
	require.Nil(t, cut.Learning)
	require.Len(t, cut.Modules, 3)
}

// A page the learner said they do not need is left out of the program: the
// route designed closes with it, its one objective asking nothing, and the
// card names it as left out on purpose. No route that goes on from it comes
// back to it — it is had, as if it had been learned.
func TestMasteryServiceDesignPathLeavesOutAPageTheLearnerDoesNotNeed(t *testing.T) {
	f := newBuildFixture(t)
	f.withLearning(lineLearning(60))
	ctx := englishContext()
	f.model.replies = openingReplies()
	first, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{
		Goal: "the whole book", Materials: theBase(), NotRequired: []string{" Page p020 "},
	})
	require.NoError(t, err)
	// The route is the stretch it would have been, closed with the page left
	// out, so the learner can see it was left out on purpose.
	require.Equal(t, append(lineSlugs(0, 20), "p020"), taughtPages(first))
	left := first.Modules[len(first.Modules)-1]
	require.Equal(t, []types.MasteryPageRef{{Slug: "p020", Title: "Page p020"}}, left.Pages)
	require.Len(t, left.KnowledgePoints, 1)
	require.Equal(t, "p020", left.KnowledgePoints[0].Page.Slug)
	require.Equal(t, "none", left.KnowledgePoints[0].Requirement,
		"what the learner does not need is not required at all")
	require.Empty(t, first.Modules[0].KnowledgePoints[0].Requirement, "a stop of the mainline asks for mastery")
	require.Equal(t, []types.MasteryPageRef{{Slug: "p020", Title: "Page p020"}}, first.Learning.LeftOut)

	// Going on: the page left out is had as if it had been learned, so the next
	// stretch neither teaches it nor shows it as left out again.
	f.model.replies = append(f.model.replies, `{"name":"Going on","description":"What comes next."}`)
	second, err := f.service.DesignPath(ctx, 7, "learner", "s1", types.MasteryDesignRequest{Continue: true})
	require.NoError(t, err)
	require.Equal(t, lineSlugs(21, 20), taughtPages(second))
	require.NotContains(t, strings.Join(taughtPages(second), ","), "p020",
		"no route goes on to a page the learner does not need")
	require.Empty(t, second.Learning.LeftOut)
}

// withoutObjectives is the modules as a card shows their shell, for comparing
// names and pages.
func withoutObjectives(modules []types.MasteryModuleView) []types.MasteryModuleView {
	shown := make([]types.MasteryModuleView, 0, len(modules))
	for _, module := range modules {
		module.KnowledgePoints = nil
		shown = append(shown, module)
	}
	return shown
}

package service

// Building a path over the real repository, with the knowledge base, its
// wiki, its library and the model that designs routes faked around it.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// fakeMasteryBase is the knowledge base a path is built on, and the retrieval
// that finds what it holds on the goal.
type fakeMasteryBase struct {
	interfaces.KnowledgeBaseService
	base    *types.KnowledgeBase
	missing bool
	// failVector refuses every pass that matches by vector.
	failVector bool
	results    []*types.SearchResult
	searches   []types.SearchParams
	// others are bases beside the first, by id.
	others map[string]*types.KnowledgeBase
	// down are the bases retrieval cannot answer for at all, keywords
	// included.
	down map[string]bool
}

func (f *fakeMasteryBase) GetKnowledgeBaseByID(_ context.Context, id string,
) (*types.KnowledgeBase, error) {
	if f.missing {
		return nil, repository.ErrKnowledgeBaseNotFound
	}
	if other, ok := f.others[id]; ok {
		return other, nil
	}
	return f.base, nil
}

func (f *fakeMasteryBase) HybridSearch(_ context.Context, id string, params types.SearchParams,
) ([]*types.SearchResult, error) {
	f.searches = append(f.searches, params)
	if f.down[id] {
		return nil, errors.New("the index is away")
	}
	if f.failVector && !params.DisableVectorMatch {
		return nil, errors.New("the embedding model is down")
	}
	return f.results, nil
}

// fakeMasteryWiki is the wiki of a knowledge base: its link graph.
type fakeMasteryWiki struct {
	interfaces.WikiPageService
	graph    *types.WikiGraphData
	fail     error
	requests []*types.WikiGraphRequest
}

func (f *fakeMasteryWiki) GetGraph(_ context.Context, req *types.WikiGraphRequest,
) (*types.WikiGraphData, error) {
	f.requests = append(f.requests, req)
	return f.graph, f.fail
}

// fakeMasteryLibrary lists the documents of a knowledge base, and reads the
// ones a learner named one by one.
type fakeMasteryLibrary struct {
	interfaces.KnowledgeService
	documents []*types.Knowledge
	fail      error
	named     []*types.Knowledge
	// byBase are the documents of a base beside the first, by id.
	byBase map[string][]*types.Knowledge
}

func (f *fakeMasteryLibrary) ListKnowledgeByKnowledgeBaseID(_ context.Context, id string,
) ([]*types.Knowledge, error) {
	if held, ok := f.byBase[id]; ok {
		return held, f.fail
	}
	return f.documents, f.fail
}

func (f *fakeMasteryLibrary) GetKnowledgeByID(_ context.Context, id string,
) (*types.Knowledge, error) {
	for _, document := range f.named {
		if document.ID == id {
			return document, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

// conceptGraph is a wiki of two subjects that do not link to each other: five
// pages on algebra and three on analysis.
func conceptGraph() *types.WikiGraphData {
	graph := &types.WikiGraphData{}
	for _, subject := range []struct {
		prefix string
		titles []string
	}{
		{"algebra", []string{"Vector spaces", "Linear maps", "Basis", "Dimension", "Eigenvalues"}},
		{"calculus", []string{"Limits", "Continuity", "Derivatives"}},
	} {
		slugs := make([]string, 0, len(subject.titles))
		for i, title := range subject.titles {
			slug := fmt.Sprintf("%s-%d", subject.prefix, i)
			slugs = append(slugs, slug)
			graph.Nodes = append(graph.Nodes,
				types.WikiGraphNode{Slug: slug, Title: title, PageType: types.WikiPageTypeConcept})
		}
		for i, from := range slugs {
			for j, to := range slugs {
				if i != j {
					graph.Edges = append(graph.Edges, types.WikiGraphEdge{Source: from, Target: to})
				}
			}
		}
	}
	return graph
}

// designedRoute is a reply that places every theme of conceptGraph.
const designedRoute = `{"description":"From vectors to spectra.","modules":[
	{"name":"Vectors","objective":"Read a vector space and name a basis","themes":["Vector spaces"],
	 "knowledge_points":[{"name":"Basis","type":"memory"},{"name":"Dimension","type":"concept"}]},
	{"name":"Maps","objective":"Compute the kernel of a linear map","themes":["Linear maps"],
	 "knowledge_points":[{"name":"Kernel","type":"procedure"}]},
	{"name":"Analysis","objective":"Explain continuity through limits","themes":["Limits"],
	 "knowledge_points":[{"name":"Continuity","type":"concept"}]}]}`

// partialRoute is a reply that leaves a theme of conceptGraph out.
const partialRoute = `{"description":"Vectors only.","modules":[
	{"name":"Vectors","objective":"Read a vector space","themes":["Vector spaces"],
	 "knowledge_points":[{"name":"Basis","type":"memory"}]}]}`

type buildFixture struct {
	*masteryServiceFixture
	service  *masteryService
	base     *fakeMasteryBase
	wiki     *fakeMasteryWiki
	library  *fakeMasteryLibrary
	model    *fakeMasteryChat
	language string
}

func newBuildFixture(t *testing.T) *buildFixture {
	t.Helper()
	fixture := newMasteryServiceFixture(t)
	f := &buildFixture{
		masteryServiceFixture: fixture,
		service:               fixture.service.(*masteryService),
		base: &fakeMasteryBase{base: &types.KnowledgeBase{
			ID: "kb-1", TenantID: 7, Name: "Linear algebra notes",
			Description:      "Vectors, matrices, and where they lead",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
		}},
		wiki:    &fakeMasteryWiki{graph: conceptGraph()},
		library: &fakeMasteryLibrary{},
		model:   &fakeMasteryChat{},
	}
	for _, document := range [][2]string{
		{"Lecture 1", "enabled"}, {"Lecture 2", "enabled"}, {"Half parsed", "disabled"},
	} {
		f.library.documents = append(f.library.documents, &types.Knowledge{
			ID: "doc-" + document[0], Title: document[0], EnableStatus: document[1],
		})
	}
	f.base.results = []*types.SearchResult{
		{ID: "chunk-1", Content: "A matrix is diagonalisable when ...", KnowledgeTitle: "Lecture 1"},
		{ID: "chunk-2", Content: "Eigenvectors satisfy ...", KnowledgeTitle: "Lecture 2"},
	}
	f.service.knowledgeBases, f.service.wikiPages, f.service.knowledge = f.base, f.wiki, f.library
	fixture.models.chat = f.model
	return f
}

// draft builds a path on the base in the fixture's language.
func (f *buildFixture) draft(name, goal string) (*types.MasteryPathDesign, error) {
	f.t.Helper()
	ctx := context.WithValue(context.Background(), types.LanguageContextKey, f.language)
	return f.service.DraftPath(ctx, 7, "learner", "kb-1", name, goal, nil)
}

// What a draft is asked of the model is what the knowledge base holds — its
// concept pages as themes, its documents in use, its passages on the goal —
// in the learner's language; what comes out is a draft holding the route,
// ready for the learner to confirm and to study.
func TestMasteryServiceDraftPathBuildsItsOutline(t *testing.T) {
	f := newBuildFixture(t)
	f.language, f.model.replies = "zh-CN", []string{designedRoute}
	goal := "学会线性代数。从向量开始。"

	design, err := f.draft("", goal)
	require.NoError(t, err)

	require.Len(t, f.model.requests, 1)
	request := f.model.requests[0]
	require.True(t, strings.HasPrefix(request.messages[0].Content, "你是精通式学习的课程架构师"),
		"the route is designed in the learner's language")
	materials := request.messages[1].Content
	for _, shown := range []string{
		`"landmark":"Vector spaces"`, `"landmark":"Limits"`,
		`"documents":["Lecture 1","Lecture 2"]`,
		`"excerpts":[{"title":"Lecture 1","text":"A matrix is diagonalisable when ..."}`,
		`"name":"Linear algebra notes"`, "学习目的地：" + goal,
	} {
		require.Contains(t, materials, shown)
	}
	require.NotContains(t, materials, "Half parsed", "a document out of use is not part of the library")
	require.Equal(t, 0.3, request.options.Temperature)
	require.Equal(t, masteryOutlineTokens, request.options.MaxTokens)
	require.Equal(t, []*types.WikiGraphRequest{{KnowledgeBaseID: "kb-1", Types: []string{"concept"}}},
		f.wiki.requests, "the concept pages are read as the graph view reads them")
	require.Len(t, f.base.searches, 1)
	search := f.base.searches[0]
	require.Equal(t, []string{"kb-1"}, search.KnowledgeBaseIDs)
	require.Equal(t, masteryOutlinePassages, search.MatchCount)
	require.Equal(t, masteryOutlineThreshold, search.VectorThreshold)
	require.Equal(t, masteryOutlineThreshold, search.KeywordThreshold)
	require.True(t, search.SkipContextEnrichment)
	require.False(t, search.DisableVectorMatch || search.DisableKeywordsMatch)

	view := design.MasteryPathView
	require.Equal(t, "path-1", view.ID)
	require.Equal(t, types.MasteryPathDraft, view.Status)
	require.Equal(t, "kb-1", view.KnowledgeBaseID)
	require.Equal(t, "学会线性代数", view.Name, "an unnamed path takes its goal's opening clause")
	require.Equal(t, goal, view.Goal)
	require.Equal(t, "From vectors to spectra.", view.Description)
	require.Empty(t, design.UnplacedThemes)
	require.EqualValues(t, 1, view.Revision, "the outline is committed as its own revision")
	require.Len(t, view.Modules, 3)
	require.Equal(t, types.MasteryModuleView{
		ID: "path-1_m0", Name: "Vectors", Order: 0,
		Objective: "Read a vector space and name a basis",
		// The design classified none of its objectives: each asks to be
		// understood, the default, and the route's card says so.
		KnowledgePoints: []types.MasteryObjectiveView{
			{ID: "path-1_m0_kp0", Name: "Basis", Type: "memory", Requirement: "understand"},
			{ID: "path-1_m0_kp1", Name: "Dimension", Type: "concept", Requirement: "understand"},
		},
	}, view.Modules[0])
	require.Equal(t, []types.MasteryObjectiveView{
		{ID: "path-1_m2_kp0", Name: "Continuity", Type: "concept", Requirement: "understand"},
	}, view.Modules[2].KnowledgePoints)

	// The aggregate holds the route the view shows, and opens on its first module.
	ctx := context.Background()
	progress, err := f.service.LoadState(ctx, 7, "path-1")
	require.NoError(t, err)
	require.True(t, mastery.HasObjectives(progress))
	require.Equal(t, "path-1_m0", progress.CurrentModuleID)
	require.Equal(t, 0, progress.CurrentKpIndex)
	require.Equal(t, mastery.KnowledgeProcedure, progress.KnowledgeTypes["path-1_m1_kp0"])
	require.Equal(t, "学会线性代数", progress.Name)

	// The draft is what the learner confirms, and what a chat then studies.
	stored, err := f.service.DescribePath(ctx, 7, "learner", "path-1")
	require.NoError(t, err)
	require.Equal(t, view, stored)
	active, err := f.service.ActivatePath(ctx, 7, "learner", "path-1")
	require.NoError(t, err)
	require.Equal(t, types.MasteryPathActive, active.Status)
	require.Equal(t, "From vectors to spectra.", active.Description, "the summary is kept on the path")
	require.EqualValues(t, 2, active.Revision)
	session, err := f.service.StartSession(ctx, 7, "learner", "path-1")
	require.NoError(t, err)
	require.Equal(t, "学会线性代数", session.Title)

	listed, err := f.service.DescribePaths(ctx, 7, "learner")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, types.MasteryPathActive, listed[0].Status)
	require.Equal(t, stored.Modules, listed[0].Modules)
	require.Equal(t, view.Description, listed[0].Description)
}

// A reply the engine rejects is repaired in the conversation: the same
// request, the reply left in it, and what was wrong with it.
func TestMasteryServiceDraftPathRepairsAReplyInConversation(t *testing.T) {
	f := newBuildFixture(t)
	f.language = "en-US"
	broken := `{"description":"x","modules":[{"name":"Vectors","objective":"Read","themes":["Vector spaces"]}]}`
	f.model.replies = []string{broken, designedRoute}

	design, err := f.draft("Linear algebra", "Diagonalise a matrix")
	require.NoError(t, err)
	require.Len(t, f.model.requests, 2)
	first, second := f.model.requests[0].messages, f.model.requests[1].messages
	require.Equal(t, first[:2], second[:2], "the retry is the same request")
	require.Len(t, second, 4)
	require.Equal(t, "assistant", second[2].Role)
	require.Equal(t, broken, second[2].Content)
	require.Equal(t, "user", second[3].Role)
	// A draft drops its bad regions; with nothing usable left the retry is
	// told which were dropped, and why.
	require.Contains(t, second[3].Content,
		"Your previous reply was rejected: The generated route contains no usable objectives "+
			"(region 1: knowledge_points is not a list)")
	require.True(t, strings.HasPrefix(first[0].Content, "You are an expert curriculum architect"))
	require.Contains(t, first[1].Content, "Topic name: Linear algebra\n")
	require.Equal(t, "Linear algebra", design.Name, "a name the learner wrote is kept")
	require.Len(t, design.Modules, 3)
}

// What a path cannot be built on is refused before anything is asked, and a
// model that never answers a route leaves no path behind.
func TestMasteryServiceDraftPathRefusesWhatItCannotBuildOn(t *testing.T) {
	f := newBuildFixture(t)
	f.model.replies = []string{designedRoute}
	ctx := context.Background()

	_, err := f.service.DraftPath(ctx, 7, "learner", "kb-1", "", "  ", nil)
	require.ErrorIs(t, err, ErrMasteryGoalRequired)
	_, err = f.service.DraftPath(ctx, 7, "learner", "  ", "", "Diagonalise", nil)
	require.ErrorIs(t, err, ErrMasteryKnowledgeBaseRequired)
	f.base.missing = true
	_, err = f.service.DraftPath(ctx, 7, "learner", "kb-1", "", "Diagonalise", nil)
	require.ErrorIs(t, err, interfaces.ErrMasterySourceNotFound)
	f.base.missing = false
	_, err = f.service.DraftPath(ctx, 8, "learner", "kb-1", "", "Diagonalise", nil)
	require.ErrorIs(t, err, interfaces.ErrMasterySourceNotFound, "the base is another tenant's")
	f.base.base.TenantID = 9
	_, err = f.service.DraftPath(ctx, 7, "learner", "kb-1", "", "Diagonalise", nil)
	require.ErrorIs(t, err, interfaces.ErrMasterySourceNotFound, "whoever asks, the base is not the tenant's")
	f.base.base.TenantID = 7
	require.Empty(t, f.model.requests, "nothing is asked of a model until there is something to design")
	require.Empty(t, f.base.searches)
	require.Empty(t, f.wiki.requests)

	f.models.none = true
	_, err = f.service.DraftPath(ctx, 7, "learner", "kb-1", "", "Diagonalise", nil)
	require.ErrorIs(t, err, interfaces.ErrMasteryNoOutlineModel)
	f.models.none = false

	// A reply with no JSON in it is asked for again with reasoning turned off
	// before the engine gives up on it; with the themes and then without
	// them, that is four requests each.
	f.model.replies = []string{
		"I cannot help with that.", "Still cannot.", "No.", "No.",
		"Not this one either.", "Nor this.", "Nope.", "Nope.",
	}
	_, err = f.service.DraftPath(ctx, 7, "learner", "kb-1", "", "Diagonalise", nil)
	require.ErrorIs(t, err, interfaces.ErrMasteryOutlineUnavailable)
	require.Len(t, f.model.requests, 8, "asked once, asked again, then asked without the themes")
	for i, request := range f.model.requests {
		if i%2 == 0 {
			require.Nil(t, request.options.Thinking, "request %d", i)
			continue
		}
		require.NotNil(t, request.options.Thinking, "request %d", i)
		require.False(t, *request.options.Thinking, "the second ask of each pair runs without reasoning")
	}
	paths, err := f.service.ListPaths(ctx, 7, "learner")
	require.NoError(t, err)
	require.Empty(t, paths, "no route, no path")

	// A model that cannot be reached is not retried into a fallback either:
	// the failure is the route's, and it says what became of it.
	f.model.requests, f.model.fail = nil, errors.New("connection reset")
	_, err = f.service.DraftPath(ctx, 7, "learner", "kb-1", "", "Diagonalise", nil)
	require.ErrorIs(t, err, interfaces.ErrMasteryOutlineUnavailable)
	require.ErrorContains(t, err, "connection reset")
	require.Empty(t, f.model.requests)
}

// Every way of reading a knowledge base is optional: a library that cannot
// be listed, a wiki that is away and a vector index that is down still make a
// route, out of what is left. A route that leaves themes out is kept, and
// says which.
func TestMasteryServiceDraftPathReadsABaseHoweverItCan(t *testing.T) {
	f := newBuildFixture(t)
	f.library.fail = errors.New("documents are not listed today")
	f.wiki.fail = errors.New("the wiki is away")
	f.base.failVector = true
	f.base.results = []*types.SearchResult{{Content: "keywords only", KnowledgeTitle: "Lecture 1"}}
	f.model.replies = []string{
		`{"description":"d","modules":[{"name":"Methods","objective":"o","knowledge_points":[{"name":"Gaussian elimination","type":"procedure"}]}]}`,
	}

	design, err := f.draft("", "Diagonalise")
	require.NoError(t, err)
	materials := f.model.requests[0].messages[1].Content
	require.NotContains(t, materials, `"themes"`, "no concept pages, no skeleton")
	require.NotContains(t, materials, `"documents"`)
	require.Contains(t, materials, "keywords only")
	require.Len(t, f.base.searches, 2)
	require.False(t, f.base.searches[0].DisableVectorMatch)
	require.True(t, f.base.searches[1].DisableVectorMatch, "keywords alone once the vector pass failed")
	require.False(t, f.base.searches[1].DisableKeywordsMatch)
	require.Empty(t, design.UnplacedThemes)
	require.Len(t, design.Modules, 1)

	// The wiki is back and the route leaves a theme out: still a path.
	f.wiki.fail, f.base.failVector = nil, false
	f.model.requests, f.model.replies = nil, []string{partialRoute, partialRoute}
	design, err = f.draft("", "Diagonalise")
	require.NoError(t, err)
	require.Len(t, f.model.requests, 2, "asked once to place what it left out")
	require.Equal(t, []string{"Limits"}, design.UnplacedThemes)
	require.Equal(t, "Vectors only.", design.Description)

	// A base with nothing to retrieve from is not searched at all.
	f.model.requests, f.model.replies = nil, []string{designedRoute, designedRoute}
	f.base.searches = nil
	f.base.base.IndexingStrategy = types.IndexingStrategy{}
	_, err = f.draft("", "Diagonalise")
	require.NoError(t, err)
	require.Empty(t, f.base.searches)
	// ... and one that matches by keywords only asks for keywords only.
	f.base.base.IndexingStrategy = types.IndexingStrategy{KeywordEnabled: true}
	_, err = f.draft("", "Diagonalise")
	require.NoError(t, err)
	require.Len(t, f.base.searches, 1)
	require.True(t, f.base.searches[0].DisableVectorMatch)
	require.False(t, f.base.searches[0].DisableKeywordsMatch)
}

// A path is described with its outline to its owner only, and one row whose
// aggregate does not decode is listed without its outline, not hidden — and
// does not hide the rest.
func TestMasteryServiceDescribesPathsToTheirOwner(t *testing.T) {
	f := newBuildFixture(t)
	ctx := context.Background()
	healthy := f.create(ctx, "learner", "Vectors", "Diagonalise a matrix")
	f.outline(ctx, healthy.ID)
	stamp := time.Now()
	require.NoError(t, f.service.paths.CreatePath(ctx, &types.MasteryPath{
		ID: "broken", TenantID: 7, UserID: "learner", KnowledgeBaseID: "kb-1", Name: "Broken",
		Goal: "a goal", Status: types.MasteryPathDraft, State: "{not the aggregate",
		CreatedAt: stamp, UpdatedAt: stamp,
	}))

	views, err := f.service.DescribePaths(ctx, 7, "learner")
	require.NoError(t, err)
	require.Len(t, views, 2)
	require.Equal(t, healthy.ID, views[0].ID, "newest first")
	require.Equal(t, []types.MasteryModuleView{{
		ID: "m1", Name: "Foundations", Objective: "",
		KnowledgePoints: []types.MasteryObjectiveView{{ID: "kp-1", Name: "Facts", Type: "memory"}},
	}}, views[0].Modules)
	require.Equal(t, "broken", views[1].ID)
	require.Empty(t, views[1].Modules)
	_, err = f.service.DescribePath(ctx, 7, "learner", "broken")
	require.Error(t, err, "reading one damaged path is an error, not an empty outline")

	_, err = f.service.DescribePath(ctx, 7, "someone-else", healthy.ID)
	require.ErrorIs(t, err, ErrMasteryPathNotFound)
	_, err = f.service.DescribePath(ctx, 8, "learner", healthy.ID)
	require.ErrorIs(t, err, ErrMasteryPathNotFound)
	nobody, err := f.service.DescribePaths(ctx, 7, "someone-else")
	require.NoError(t, err)
	require.Empty(t, nobody)
}

// A path its learner did not name is named after its goal's opening clause:
// the sentence they wrote, cut to a card, while the goal stays whole.
func TestMasteryServiceCreatePathNamesAPathAfterItsGoal(t *testing.T) {
	f := newMasteryServiceFixture(t)
	goal := "Master linear algebra, matrices and all, from first principles to the spectral theorem"
	path := f.create(context.Background(), "learner", "", goal)
	require.Equal(t, "Master linear algebra, matrices…", path.Name)
	require.Equal(t, goal, path.Goal)
	progress, err := f.service.LoadState(context.Background(), 7, path.ID)
	require.NoError(t, err)
	require.Equal(t, path.Name, progress.Name, "the aggregate is named as its row is")
}

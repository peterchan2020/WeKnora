package service

// The learning graph over its real repository, in a database: what a build
// writes — onto the pages, between them, and on the row of the graph — is what
// the next read finds, and a route is cut from it. From the wiki's pages to
// what the tutor is shown of the first step, with only the model and the queue
// faked.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// storeWikiPage is one page of the fixture's wiki as the wiki keeps it.
type storeWikiPage struct {
	slug, title, summary, subject string
	// place is where the page first stands in the material.
	place int
}

// storeWiki is algebraGraph()'s wiki as pages: two subjects, each a run of
// pages in the order of the material, and a page among them that is not
// something to learn.
func storeWiki() []storeWikiPage {
	return []storeWikiPage{
		{"algebra-0", "Vector spaces", "What a vector space is", "algebra", 0},
		{"algebra-1", "Linear maps", "What a linear map does", "algebra", 1},
		{"algebra-2", "Basis", "What a basis is", "algebra", 2},
		{"algebra-3", "Dimension", "What dimension counts", "algebra", 3},
		{"algebra-4", "Eigenvalues", "What an eigenvalue is", "algebra", 4},
		{"calculus-0", "Limits", "What a limit is", "analysis", 5},
		{"calculus-1", "Continuity", "What continuity is", "analysis", 6},
		{"calculus-2", "Derivatives", "What a derivative is", "analysis", 7},
	}
}

// storedWiki is the fixture's wiki in a database, on the graph's tables: each
// page built from one passage of one document, and saying nothing yet of what
// it teaches.
func storedWiki(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "wiki.db")+
		"?_busy_timeout=5000&_journal_mode=WAL"), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.WikiPage{}, &types.WikiPageRelation{},
		&types.WikiLearningGraph{}, &types.WikiLearningBatch{}, &types.TaskPendingOp{}, &types.Chunk{}))
	pages, chunks := []*types.WikiPage{}, []*types.Chunk{}
	for index, page := range storeWiki() {
		pages = append(pages, &types.WikiPage{
			ID: fmt.Sprintf("page-%d", index), TenantID: 7, KnowledgeBaseID: "kb-1",
			Slug: page.slug, Title: page.title, Summary: page.summary,
			PageType: types.WikiPageTypeConcept, Status: types.WikiPageStatusPublished,
			Content: page.title + " 是……", Version: 1,
			SourceRefs: types.StringArray{"doc-1|讲义.pdf"}, ChunkRefs: types.StringArray{page.slug + "-chunk"},
			PageMetadata: types.JSON(`{"category":"` + page.subject + `"}`),
		})
		chunks = append(chunks, &types.Chunk{
			ID: page.slug + "-chunk", TenantID: 7, KnowledgeID: "doc-1", ChunkIndex: page.place, IsEnabled: true,
		})
	}
	require.NoError(t, db.Create(&chunks).Error)
	require.NoError(t, db.Create(&pages).Error)
	return db
}

// storeChat is the one model a build and a route both ask: it answers each
// kind of question from what the prompt shows it, and keeps what it was asked.
type storeChat struct {
	mu    sync.Mutex
	asked []string
}

func (f *storeChat) Chat(_ context.Context, messages []chat.Message, _ *chat.ChatOptions,
) (*types.ChatResponse, error) {
	prompt := messages[len(messages)-1].Content
	f.mu.Lock()
	f.asked = append(f.asked, prompt)
	f.mu.Unlock()
	return &types.ChatResponse{Content: storeAnswer(prompt)}, nil
}

func (f *storeChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	return nil, errors.New("nothing here is streamed")
}

func (f *storeChat) GetModelName() string { return "the model that reads pages and names routes" }
func (f *storeChat) GetModelID() string   { return "model-store" }

// calls is how many questions the model has been asked.
func (f *storeChat) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked)
}

// askedAbout is how many of the model's calls showed what needle is in.
func (f *storeChat) askedAbout(needle string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, prompt := range f.asked {
		if strings.Contains(prompt, needle) {
			count++
		}
	}
	return count
}

// storeAnswer is the model's reply to a question, by what the question asks.
func storeAnswer(prompt string) string {
	switch {
	case strings.Contains(prompt, `{"teachable":["slug"`):
		// Every page of this wiki is a concept: there is nothing to sort.
		return `{"teachable":[]}`
	case strings.Contains(prompt, "<page>"):
		return storeAnnotations(envelopeBody(prompt, "<page>", "</page>"))
	case strings.Contains(prompt, `{"relations":[`):
		return storeRelations(envelopeBody(prompt, "<pages>", "</pages>"))
	case strings.Contains(prompt, "A learner wants to start a mastery route."):
		return chosenTargets
	default:
		return algebraNaming
	}
}

// storeAnnotations is what each page of the fixture is read as teaching. The
// page rewritten says one thing more than it did.
func storeAnnotations(page string) string {
	var shown mastery.AnnotationInput
	if json.Unmarshal([]byte(page), &shown) != nil {
		return `{"teachable":false}`
	}
	if shown.Title == "Eigenvalues" && strings.Contains(shown.Content, "（重写）") {
		return `{"teachable":true,"key_ideas":[{"name":"Characteristic polynomial","type":"procedure"},` +
			`{"name":"Diagonalisation","type":"procedure"},{"name":"Jordan form","type":"concept"}],"difficulty":4}`
	}
	switch shown.Title {
	case "Vector spaces":
		return `{"teachable":true,"key_ideas":[{"name":"Vector space axioms",` +
			`"summary":"A set closed under addition and scaling","type":"concept"},` +
			`{"name":"Subspaces","type":"concept"}],"difficulty":1,` +
			`"misconceptions":["把任何子集都当成子空间"]}`
	case "Linear maps":
		return `{"teachable":true,"key_ideas":[{"name":"Kernel and image","type":"concept"},` +
			`{"name":"Rank","type":"memory"}],"difficulty":2}`
	case "Basis":
		return `{"teachable":true,"key_ideas":[{"name":"Linear independence","type":"concept"},` +
			`{"name":"Coordinates","type":"procedure"}],"difficulty":2}`
	case "Dimension":
		return `{"teachable":false}`
	case "Eigenvalues":
		return `{"teachable":true,"key_ideas":[{"name":"Characteristic polynomial","type":"procedure"},` +
			`{"name":"Diagonalisation","type":"procedure"}],"difficulty":4,"prerequisite_note":"先会线性映射",` +
			`"misconceptions":["特征值总是实数","每个矩阵都可对角化"]}`
	case "Limits":
		return `{"teachable":true,"key_ideas":[{"name":"Epsilon and delta","type":"concept"}],"difficulty":2}`
	case "Continuity":
		return `{"teachable":true,"key_ideas":[{"name":"Continuous functions","type":"concept"}],"difficulty":2}`
	case "Derivatives":
		return `{"teachable":true,"key_ideas":[{"name":"Difference quotients","type":"procedure"}],"difficulty":3}`
	}
	return `{"teachable":false}`
}

// storeEdge is a relation of the fixture: what needs what, and why.
type storeEdge struct {
	source, target, why string
	weight              float64
}

// storeEdges is how the pages of the fixture stand to one another, as
// algebraGraph has them.
var storeEdges = []storeEdge{
	{"algebra-2", "algebra-0", "A basis is a set of vectors in a space", 0.9},
	{"algebra-1", "algebra-2", "A map is read through the basis it sends", 0.8},
	{"algebra-4", "algebra-1", "Eigenvalues are of a linear map", 0.9},
	{"calculus-1", "calculus-0", "Continuity is defined through limits", 0.9},
	{"calculus-2", "calculus-1", "A derivative is a limit of a continuous quotient", 0.7},
}

// storeRelations names the edges between the pages a relation question shows.
func storeRelations(pages string) string {
	var shown struct {
		Pages []struct {
			Slug string `json:"slug"`
		} `json:"pages"`
	}
	if json.Unmarshal([]byte(pages), &shown) != nil {
		return "{}"
	}
	there := map[string]bool{}
	for _, page := range shown.Pages {
		there[page.Slug] = true
	}
	relations := []map[string]any{}
	for _, edge := range storeEdges {
		if there[edge.source] && there[edge.target] {
			relations = append(relations, map[string]any{
				"source": edge.source, "target": edge.target, "relation": "requires",
				"weight": edge.weight, "rationale": edge.why,
			})
		}
	}
	encoded, _ := json.Marshal(map[string]any{"relations": relations})
	return string(encoded)
}

// storeModels is the model service: one chat model, the workspace's.
type storeModels struct {
	interfaces.ModelService
	chat chat.Chat
}

func (f *storeModels) ListModels(context.Context) ([]*types.Model, error) {
	return []*types.Model{{ID: "model-store", Type: types.ModelTypeKnowledgeQA,
		Status: types.ModelStatusActive, DefaultFor: []string{"Utility"}}}, nil
}

func (f *storeModels) GetChatModel(context.Context, string) (chat.Chat, error) {
	return f.chat, nil
}

func (f *storeModels) GetModelByID(context.Context, string) (*types.Model, error) {
	return &types.Model{ID: "model-store", Parameters: types.ModelParameters{}}, nil
}

// storedGraphs is the learning graph service over the wiki's database, with
// the wiki's search finding the eigenvalues page first.
func storedGraphs(db *gorm.DB, model chat.Chat, enqueuer *fakeLearningEnqueuer,
	pending interfaces.TaskPendingOpsRepository,
) *wikiLearningGraphService {
	service := NewWikiLearningGraphService(repository.NewWikiLearningGraphRepository(db),
		fakeLearningPages{found: []*types.WikiPage{
			{Slug: "algebra-4"}, {Slug: "algebra-3"}, {Slug: "unheard-of"},
		}}, nil, fakeLearningKnowledge{}, &storeModels{chat: model}, enqueuer, pending, nil).(*wikiLearningGraphService)
	ids := 0
	service.newID = func() string {
		ids++
		return fmt.Sprintf("relation-%d", ids)
	}
	return service
}

// storedLearning is what a page keeps it teaches, as the database holds it,
// with the rest of what its metadata says.
func storedLearning(t *testing.T, db *gorm.DB, slug string) (types.WikiPageLearning, map[string]any) {
	t.Helper()
	var page types.WikiPage
	require.NoError(t, db.Where("slug = ?", slug).First(&page).Error)
	metadata := map[string]any{}
	require.NoError(t, json.Unmarshal(page.PageMetadata, &metadata))
	learning, ok := readPageLearning(page.PageMetadata)
	require.True(t, ok, "page %s keeps what it teaches", slug)
	return learning, metadata
}

// storedRelations are the relations kept on the wiki's pages, in edge order,
// each without its id and stamps.
func storedRelations(t *testing.T, db *gorm.DB) ([]types.WikiPageRelation, []string) {
	t.Helper()
	var rows []*types.WikiPageRelation
	require.NoError(t, db.Order("source_slug, target_slug").Find(&rows).Error)
	relations, ids := []types.WikiPageRelation{}, []string{}
	for _, row := range rows {
		ids = append(ids, row.ID)
		relations = append(relations, types.WikiPageRelation{
			TenantID: row.TenantID, KnowledgeBaseID: row.KnowledgeBaseID,
			SourceSlug: row.SourceSlug, TargetSlug: row.TargetSlug, Relation: row.Relation,
			Weight: row.Weight, Rationale: row.Rationale, Origin: row.Origin, Status: row.Status,
			SourceVersion: row.SourceVersion, TargetVersion: row.TargetVersion,
		})
	}
	return relations, ids
}

// routeOfPath is the fixture's route as a path of another id carries it: the
// objectives are named for their own path.
func routeOfPath(pathID string, route []types.MasteryModuleView) []types.MasteryModuleView {
	renamed := func(id string) string { return pathID + strings.TrimPrefix(id, "path-1") }
	moved := []types.MasteryModuleView{}
	for _, module := range route {
		module.ID = renamed(module.ID)
		points := []types.MasteryObjectiveView{}
		for _, held := range module.KnowledgePoints {
			point := held
			point.ID = renamed(point.ID)
			point.Prerequisites = nil
			for _, prerequisite := range held.Prerequisites {
				point.Prerequisites = append(point.Prerequisites, renamed(prerequisite))
			}
			points = append(points, point)
		}
		module.KnowledgePoints = points
		moved = append(moved, module)
	}
	return moved
}

// From the wiki's pages to what the tutor is shown of the first step, through
// the database. A document added to the knowledge base builds its graph there
// — what each page teaches is written onto the page, beside what its metadata
// said before; the relations are kept as the build's own; the row of the graph
// says what it was built from — and the route is cut from it. A page rewritten
// makes the graph stale: the next route is cut from the graph as it was built,
// asked nothing of the pages and building nothing, for a graph follows the
// base's files and not its routes. The build that follows the next change to
// the files reads the rewritten page and nothing else, and the route after
// that is cut from the graph as it stands.
func TestMasteryServiceCutsARouteFromAGraphKeptInADatabase(t *testing.T) {
	f := newBuildFixture(t)
	db := storedWiki(t)
	model := &storeChat{}
	enqueuer := &fakeLearningEnqueuer{}
	pending := repository.NewTaskPendingOpsRepository(db)
	f.service.learning = storedGraphs(db, model, enqueuer, pending)
	f.service.models = &storeModels{chat: model}
	ctx := context.WithValue(englishContext(), types.TenantIDContextKey, uint64(7))
	design := func(session string) *types.MasteryPathDesign {
		t.Helper()
		design, err := f.service.DesignPath(ctx, 7, "learner", session, types.MasteryDesignRequest{
			Goal: "Diagonalise a matrix", Materials: theBase(),
		})
		require.NoError(t, err)
		return design
	}
	// changeFiles is a document added to the knowledge base, or parsed again:
	// a note that its graph is due, the pass that follows the document
	// claiming the note and asking for a build, and the build itself.
	changeFiles := func() {
		t.Helper()
		markLearningGraphDue(ctx, pending, 7, "kb-1")
		f.service.learning.FollowFinalize(ctx,
			[]byte(`{"tenant_id":7,"knowledge_base_id":"kb-1","language":"en-US"}`))
		require.NotEmpty(t, enqueuer.tasks)
		require.NoError(t, f.service.learning.Handle(ctx,
			asynq.NewTask(types.TypeWikiLearningGraph, enqueuer.tasks[len(enqueuer.tasks)-1].Payload())))
	}

	changeFiles()

	// What building the graph asked: each of the eight pages what it teaches,
	// and the pages of one another once — nothing else.
	require.Equal(t, 8, model.askedAbout("<page>"), "every page is read once")
	require.Equal(t, 1, model.askedAbout(`{"relations":[`), "the pages are asked about one another once")
	require.Equal(t, 9, model.calls(), "and nothing else")
	require.Len(t, enqueuer.tasks, 1)
	require.JSONEq(t, `{"tenant_id":7,"knowledge_base_id":"kb-1","language":"en-US"}`,
		string(enqueuer.tasks[0].Payload()))

	// The route is cut from it, with its two questions and no build of its own.
	first := design("s1")
	require.Equal(t, 1, model.askedAbout("A learner wants to start a mastery route."))
	require.Equal(t, 1, model.askedAbout("<route>"))
	require.Equal(t, 11, model.calls(), "the route's two questions, and nothing else")
	require.Len(t, enqueuer.tasks, 1, "a route built a graph")

	// What the build wrote is what the database holds: a page keeps what it
	// teaches beside what its metadata said before, and is the page it was.
	learning, metadata := storedLearning(t, db, "algebra-4")
	require.Equal(t, "algebra", metadata["category"])
	require.Equal(t, types.WikiPageLearning{
		KeyIdeas: []types.WikiPageIdea{
			{ID: "k1", Name: "Characteristic polynomial", Type: "procedure"},
			{ID: "k2", Name: "Diagonalisation", Type: "procedure"},
		},
		Difficulty: 4, PrerequisiteNote: "先会线性映射",
		Misconceptions: []string{"特征值总是实数", "每个矩阵都可对角化"},
		Teachable:      true, Version: 1,
	}, learning)
	learning, _ = storedLearning(t, db, "algebra-3")
	require.Equal(t, types.WikiPageLearning{
		KeyIdeas: []types.WikiPageIdea{}, Teachable: false, Version: 1,
	}, learning, "a page that is not something to learn is written down as that")
	var page types.WikiPage
	require.NoError(t, db.Where("slug = ?", "algebra-4").First(&page).Error)
	require.Equal(t, 1, page.Version, "a page annotated is not a page edited")
	require.Equal(t, "What an eigenvalue is", page.Summary)

	// The relations are the build's own, and the row of the graph says what it
	// was built from.
	kept, ids := storedRelations(t, db)
	require.Len(t, kept, 5)
	for index, edge := range []storeEdge{storeEdges[1], storeEdges[0], storeEdges[2], storeEdges[3], storeEdges[4]} {
		require.Equal(t, types.WikiPageRelation{
			TenantID: 7, KnowledgeBaseID: "kb-1",
			SourceSlug: edge.source, TargetSlug: edge.target, Relation: mastery.RelationRequires,
			Weight: edge.weight, Rationale: edge.why, Origin: "llm", Status: "proposed",
			SourceVersion: 1, TargetVersion: 1,
		}, kept[index])
	}
	row, err := repository.NewWikiLearningGraphRepository(db).GetGraph(ctx, "kb-1")
	require.NoError(t, err)
	require.Equal(t, types.WikiLearningGraphReady, row.Status)
	require.Equal(t, uint64(7), row.TenantID)
	require.NotEmpty(t, row.Fingerprint)
	require.Empty(t, row.Error)
	require.NotNil(t, row.BuiltAt)
	var stats types.WikiLearningGraphStats
	require.NoError(t, json.Unmarshal(row.Stats, &stats))
	require.Equal(t, types.WikiLearningGraphStats{
		Pages: 8, Teachable: 7, Ideas: 11, Relations: 5, Requires: 5, Calls: 9, Annotated: 8,
	}, stats)

	// The route is cut from it, and started, the tutor is shown the page the
	// first step teaches — with what a build read onto it.
	require.Equal(t, "From vectors to eigenvalues", first.MasteryPathView.Name)
	require.Equal(t, eigenvaluesRoute(), first.MasteryPathView.Modules)
	require.Equal(t, eigenwaysRoute(), first.Learning)
	require.Empty(t, first.LearningGraph, "the graph is up to date with the pages")
	_, err = f.service.ConfirmPath(ctx, 7, "learner", "s1")
	require.NoError(t, err)
	outcome, err := f.service.Status(ctx, 7, first.ID, mastery.StatusOptions{SessionID: "s1"})
	require.NoError(t, err)
	status := payloadOf(t, outcome, "mastery_status")
	next, ok := status["next"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, map[string]any{
		"slug": "algebra-0", "title": "Vector spaces", "idea": "Vector space axioms",
		"summary":        "A set closed under addition and scaling",
		"misconceptions": []string{"把任何子集都当成子空间"},
	}, next["page"])

	// What the card reads is what the service writes. A route cut from a graph
	// says so by what it was cut from, and the ground floor of its modules
	// carries no layer — the card reads a route's stages off the route, not
	// off a number the service leaves out.
	encoded, err := json.Marshal(tools.MasteryDesignResult(first).Data)
	require.NoError(t, err)
	var wire struct {
		Display string `json:"display_type"`
		Route   struct {
			Learning      json.RawMessage  `json:"learning"`
			LearningGraph string           `json:"learning_graph"`
			Modules       []map[string]any `json:"modules"`
		} `json:"mastery_route"`
	}
	require.NoError(t, json.Unmarshal(encoded, &wire))
	require.Equal(t, "mastery_route", wire.Display)
	require.JSONEq(t, `{"targets":[`+
		`{"slug":"algebra-0","title":"Vector spaces"},{"slug":"algebra-2","title":"Basis"},`+
		`{"slug":"algebra-1","title":"Linear maps"},{"slug":"algebra-4","title":"Eigenvalues"}],`+
		`"layers":{"algebra-0":0,"algebra-1":2,"algebra-2":1,"algebra-4":3,`+
		`"calculus-0":0,"calculus-1":1,"calculus-2":2},`+
		`"relations":[{"source":"algebra-2","target":"algebra-0","rationale":"A basis is a set of vectors in a space"},`+
		`{"source":"algebra-1","target":"algebra-2","rationale":"A map is read through the basis it sends"},`+
		`{"source":"algebra-4","target":"algebra-1","rationale":"Eigenvalues are of a linear map"},`+
		`{"source":"calculus-1","target":"calculus-0","rationale":"Continuity is defined through limits"},`+
		`{"source":"calculus-2","target":"calculus-1","rationale":"A derivative is a limit of a continuous quotient"}],`+
		`"omitted":[],"leads_to":"Eigenvalues","stops":[`+
		`{"slug":"algebra-0","title":"Vector spaces"},{"slug":"algebra-2","title":"Basis"},`+
		`{"slug":"algebra-1","title":"Linear maps"},{"slug":"algebra-4","title":"Eigenvalues"}]}`,
		string(wire.Route.Learning))
	require.Empty(t, wire.Route.LearningGraph, "a graph up to date with the pages is not spoken of")
	require.Len(t, wire.Route.Modules, 5)
	require.NotContains(t, wire.Route.Modules[0], "layer", "the ground floor carries no layer")
	require.Equal(t, []any{map[string]any{"slug": "algebra-0", "title": "Vector spaces"}},
		wire.Route.Modules[0]["pages"], "the pages a module teaches")
	require.Equal(t, float64(1), wire.Route.Modules[1]["layer"])
	// An objective says which page and idea it is, and what it needs first —
	// and says nothing of either when there is none.
	ground := wire.Route.Modules[0]["knowledge_points"].([]any)[0].(map[string]any)
	require.Equal(t, map[string]any{"slug": "algebra-0", "title": "Vector spaces", "idea": "Vector space axioms"},
		ground["page"])
	require.NotContains(t, ground, "prerequisites")
	raised := wire.Route.Modules[1]["knowledge_points"].([]any)[0].(map[string]any)
	require.Equal(t, []any{"path-1_m0_kp0", "path-1_m0_kp1"}, raised["prerequisites"])

	// A page rewritten is a graph built before the pages as they stand.
	asked := model.calls()
	require.NoError(t, db.Model(&types.WikiPage{}).Where("slug = ?", "algebra-4").
		Updates(map[string]any{"version": 2, "content": "Eigenvalues 是……（重写）"}).Error)
	if _, current, err := f.service.learning.Graph(ctx, "kb-1"); err != nil || current {
		t.Fatalf("Graph after a page was rewritten: current=%v %v", current, err)
	}
	stale := design("s2")
	require.Equal(t, types.MasteryLearningGraphStale, stale.LearningGraph)
	require.Equal(t, routeOfPath("path-2", eigenvaluesRoute()), stale.MasteryPathView.Modules,
		"the route is cut from the graph as it was built")
	require.Equal(t, asked+2, model.calls(), "a stale graph is handed over with only the route's two questions")
	require.Len(t, enqueuer.tasks, 1, "nothing is built for a route: the graph follows the base's files")

	// The files change again: the build that follows reads the rewritten page
	// and nothing else; the relations are the new build's own, in the place of
	// the old.
	changeFiles()
	require.Equal(t, asked+4, model.calls(), "the page, and the pages of one another once")
	require.Equal(t, 9, model.askedAbout("<page>"))
	learning, _ = storedLearning(t, db, "algebra-4")
	require.Equal(t, types.WikiPageLearning{
		KeyIdeas: []types.WikiPageIdea{
			{ID: "k1", Name: "Characteristic polynomial", Type: "procedure"},
			{ID: "k2", Name: "Diagonalisation", Type: "procedure"},
			{ID: "k3", Name: "Jordan form", Type: "concept"},
		},
		Difficulty: 4, Teachable: true, Version: 2,
	}, learning)
	learning, _ = storedLearning(t, db, "algebra-0")
	require.Equal(t, 1, learning.Version, "a page untouched is not read again")
	// The edges stand as they did, on the pages as they stand: the one from the
	// page rewritten is read from its new version.
	again, rebuilt := storedRelations(t, db)
	expected := append([]types.WikiPageRelation{}, kept...)
	for index := range expected {
		if expected[index].SourceSlug == "algebra-4" {
			expected[index].SourceVersion = 2
		}
	}
	require.Equal(t, expected, again)
	require.NotEmpty(t, rebuilt)
	for _, id := range rebuilt {
		require.NotContains(t, ids, id, "a relation of the old build is not kept")
	}
	if _, current, err := f.service.learning.Graph(ctx, "kb-1"); err != nil || !current {
		t.Fatalf("Graph after the build that followed: current=%v %v", current, err)
	}

	// The route after that is cut from the graph as it stands, with nothing
	// built for it: the rewritten page teaches one thing more.
	fresh := design("s3")
	require.Empty(t, fresh.LearningGraph)
	require.Equal(t, asked+6, model.calls())
	require.Len(t, enqueuer.tasks, 2, "nothing more is scheduled")
	modules := fresh.MasteryPathView.Modules
	require.Equal(t, routeOfPath("path-3", eigenvaluesRoute())[:3], modules[:3])
	last := modules[3].KnowledgePoints
	require.Len(t, last, 3)
	names := []string{}
	for _, objective := range last {
		names = append(names, objective.Name)
	}
	require.Equal(t, []string{"Characteristic polynomial", "Diagonalisation", "Jordan form"}, names)
	require.Equal(t, types.MasteryObjectiveView{
		ID: "path-3_m3_kp2", Name: "Jordan form", Type: "concept",
		Prerequisites: []string{"path-3_m2_kp0", "path-3_m2_kp1"},
		Page:          &types.MasteryObjectivePage{Slug: "algebra-4", Title: "Eigenvalues", Idea: "Jordan form"},
	}, last[2])
}

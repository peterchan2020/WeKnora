package service

// The learning graph of a wiki built and read without a real model, a real
// base or a real queue: what a build writes, what it writes again, and what a
// route waiting for it is told.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

type learningPageFixture struct {
	slug, title, pageType string
	chunks                []string
	content               string
}

// learningWiki is a small wiki in a textbook's order, with two entities: one
// that is a thing to know of, one that is something to learn.
func learningWiki() []learningPageFixture {
	return []learningPageFixture{
		{"concept/tokens", "词元", types.WikiPageTypeConcept, []string{"c1"}, "词元是……"},
		{"concept/vectors", "词向量", types.WikiPageTypeConcept, []string{"c2"}, "词向量是……"},
		{"concept/rag", "RAG", types.WikiPageTypeConcept, []string{"c3"}, "RAG 是……"},
		{"entity/acme", "Acme Corp", types.WikiPageTypeEntity, nil, "Acme Corp 是一家……"},
		{"entity/transformer", "Transformer", types.WikiPageTypeEntity, []string{"c0"}, "Transformer 是……"},
	}
}

// fakeLearningRepo is the graph's storage in memory: the pages with their
// metadata, the chunk positions, the relations and the row of the last build.
type fakeLearningRepo struct {
	mu        sync.Mutex
	pages     map[string]*types.WikiPage
	positions map[string]types.ChunkPosition
	relations []*types.WikiPageRelation
	row       *types.WikiLearningGraph
}

func newFakeLearningRepo(fixtures []learningPageFixture) *fakeLearningRepo {
	repo := &fakeLearningRepo{
		pages: map[string]*types.WikiPage{},
		positions: map[string]types.ChunkPosition{
			"c1": {ID: "c1", KnowledgeID: "doc-1", ChunkIndex: 1},
			"c2": {ID: "c2", KnowledgeID: "doc-1", ChunkIndex: 2},
			"c3": {ID: "c3", KnowledgeID: "doc-1", ChunkIndex: 3},
			"c0": {ID: "c0", KnowledgeID: "doc-1", ChunkIndex: 0},
		},
	}
	for _, fixture := range fixtures {
		repo.pages[fixture.slug] = &types.WikiPage{
			Slug: fixture.slug, Title: fixture.title, PageType: fixture.pageType,
			Status: types.WikiPageStatusPublished, Content: fixture.content, Version: 1,
			ChunkRefs: fixture.chunks, SourceRefs: []string{"doc-1|讲义.pdf"},
			PageMetadata: types.JSON(`{}`),
		}
	}
	return repo
}

func (r *fakeLearningRepo) ListLearningPages(_ context.Context, _ string) ([]*types.WikiPage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rows := []*types.WikiPage{}
	for _, page := range r.pages {
		if page.Status != types.WikiPageStatusArchived {
			copied := *page
			rows = append(rows, &copied)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Slug < rows[j].Slug })
	return rows, nil
}

func (r *fakeLearningRepo) UpdatePageMetadata(_ context.Context, _, slug string, metadata types.JSON) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if page := r.pages[slug]; page != nil {
		page.PageMetadata = append(types.JSON{}, metadata...)
	}
	return nil
}

func (r *fakeLearningRepo) ListChunkPositions(_ context.Context, ids []string,
) (map[string]types.ChunkPosition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	found := map[string]types.ChunkPosition{}
	for _, id := range ids {
		if position, ok := r.positions[id]; ok {
			found[id] = position
		}
	}
	return found, nil
}

func (r *fakeLearningRepo) ReplaceRelations(_ context.Context, _ uint64, _ string,
	relations []*types.WikiPageRelation,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := []*types.WikiPageRelation{}
	for _, relation := range r.relations {
		if relation.Origin != "llm" {
			kept = append(kept, relation)
		}
	}
	r.relations = append(kept, relations...)
	return nil
}

func (r *fakeLearningRepo) ListRelations(_ context.Context, _ string) ([]*types.WikiPageRelation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*types.WikiPageRelation{}, r.relations...), nil
}

func (r *fakeLearningRepo) GetGraph(_ context.Context, _ string) (*types.WikiLearningGraph, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.row == nil {
		return nil, nil
	}
	copied := *r.row
	return &copied, nil
}

func (r *fakeLearningRepo) SaveGraph(_ context.Context, graph *types.WikiLearningGraph) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := *graph
	r.row = &copied
	return nil
}

func (r *fakeLearningRepo) DeleteByKnowledgeBaseID(context.Context, uint64, string) error { return nil }

// learning is what a page keeps it teaches.
func (r *fakeLearningRepo) learning(slug string) (types.WikiPageLearning, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return readPageLearning(r.pages[slug].PageMetadata)
}

type fakeLearningKnowledge struct {
	interfaces.KnowledgeService
}

func (fakeLearningKnowledge) ListKnowledgeByKnowledgeBaseID(context.Context, string,
) ([]*types.Knowledge, error) {
	return []*types.Knowledge{{ID: "doc-1", Title: "讲义.pdf", CreatedAt: time.Unix(0, 0)}}, nil
}

type fakeLearningPages struct {
	interfaces.WikiPageService
	found []*types.WikiPage
}

func (f fakeLearningPages) SearchPages(context.Context, string, string, int) ([]*types.WikiPage, error) {
	return f.found, nil
}

// fakeLearningEnqueuer is the queue a scheduled build is put on: it keeps what
// was put there, with the id each was given, and refuses as told.
type fakeLearningEnqueuer struct {
	mu    sync.Mutex
	tasks []*asynq.Task
	opts  [][]asynq.Option
	err   error
}

func (f *fakeLearningEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tasks = append(f.tasks, task)
	f.opts = append(f.opts, opts)
	if f.err != nil {
		return nil, f.err
	}
	return &asynq.TaskInfo{ID: "learning", Type: task.Type()}, nil
}

// idOf is the id the n-th build scheduled was given.
func (f *fakeLearningEnqueuer) idOf(t *testing.T, n int) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, opt := range f.opts[n] {
		if opt.Type() == asynq.TaskIDOpt {
			return opt.Value().(string)
		}
	}
	t.Fatalf("the build %d was scheduled with no id", n)
	return ""
}

// fakeLearningChat answers a build's three kinds of call from what the prompt
// shows, and keeps what it was asked.
type fakeLearningChat struct {
	mu    sync.Mutex
	asked []string
	delay time.Duration
	fail  error
}

func (f *fakeLearningChat) Chat(_ context.Context, messages []chat.Message, _ *chat.ChatOptions,
) (*types.ChatResponse, error) {
	prompt := messages[len(messages)-1].Content
	f.mu.Lock()
	f.asked = append(f.asked, prompt)
	f.mu.Unlock()
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	if f.fail != nil {
		return nil, f.fail
	}
	return &types.ChatResponse{Content: f.answer(prompt)}, nil
}

func (f *fakeLearningChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	return nil, errors.New("a build is never streamed")
}

func (f *fakeLearningChat) GetModelName() string { return "the model that reads pages" }
func (f *fakeLearningChat) GetModelID() string   { return "model-learning" }

func (f *fakeLearningChat) answer(prompt string) string {
	switch {
	case strings.Contains(prompt, `{"teachable":["slug"`):
		return `Here you go: {"teachable":["entity/transformer","entity/made-up"]}`
	case strings.Contains(prompt, "<page>"):
		return learningAnnotations(annotatedTitle(prompt))
	default:
		return learningRelationsJSON(prompt)
	}
}

// askedAbout is how many of the model's calls showed what needle is in.
func (f *fakeLearningChat) askedAbout(needle string) int {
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

// annotatedTitle is the title of the page an annotation prompt shows.
func annotatedTitle(prompt string) string {
	var shown mastery.AnnotationInput
	if json.Unmarshal([]byte(envelopeBody(prompt, "<page>", "</page>")), &shown) != nil {
		return ""
	}
	return shown.Title
}

// envelopeBody is what the last <open> of a prompt holds up to its closing
// tag: the material inside the envelope, not the tag the instructions name.
func envelopeBody(prompt, open, close string) string {
	start := strings.LastIndex(prompt, open)
	if start < 0 {
		return ""
	}
	start += len(open)
	end := strings.Index(prompt[start:], close)
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(prompt[start : start+end])
}

// learningAnnotations is what each page of the fixture is read as teaching.
func learningAnnotations(title string) string {
	switch title {
	case "词元":
		return `{"teachable":true,"key_ideas":[{"name":"切分","summary":"能把一句话切成词元","type":"concept"},` +
			`{"name":"子词","summary":"能说出子词的作用","type":"memory"}],"difficulty":1}`
	case "词向量":
		return `{"teachable":true,"key_ideas":[{"name":"分布表示","type":"concept"}],"difficulty":2}`
	case "RAG":
		return `{"teachable":true,"key_ideas":[{"name":"查询改写","type":"procedure"},` +
			`{"name":"引用","type":"design"}],"difficulty":3}`
	case "Transformer":
		return `{"teachable":true,"key_ideas":[{"name":"注意力","type":"concept"}]}`
	}
	return `{"teachable":false}`
}

// learningRelationsJSON names, for every pair of pages a relation prompt
// shows, the page that comes first in the material as what the other needs.
func learningRelationsJSON(prompt string) string {
	var shown struct {
		Pages []struct {
			Slug  string `json:"slug"`
			Order int    `json:"order"`
		} `json:"pages"`
	}
	body := envelopeBody(prompt, "<pages>", "</pages>")
	if json.Unmarshal([]byte(body), &shown) != nil {
		return "{}"
	}
	relations := []map[string]any{}
	for i, page := range shown.Pages {
		for _, other := range shown.Pages[i+1:] {
			if page.Order < other.Order {
				relations = append(relations, map[string]any{
					"source": other.Slug, "target": page.Slug, "relation": "requires", "weight": 0.9,
					"rationale": page.Slug + " 是先修",
				})
			}
		}
	}
	encoded, _ := json.Marshal(map[string]any{"relations": relations})
	return string(encoded)
}

func newLearningService(repo *fakeLearningRepo, model chat.Chat, enqueuer *fakeLearningEnqueuer,
) *wikiLearningGraphService {
	service := NewWikiLearningGraphService(repo, fakeLearningPages{}, nil, fakeLearningKnowledge{},
		nil, enqueuer, nil).(*wikiLearningGraphService)
	ids := 0
	service.newID = func() string {
		ids++
		return fmt.Sprintf("relation-%d", ids)
	}
	return service
}

// A build reads onto every page worth learning from what it teaches, has the
// relations between those pages named, and says what the graph was built from
// — and a route then reads all of it without a model.
func TestWikiLearningGraphIsBuiltOnceAndRead(t *testing.T) {
	repo := newFakeLearningRepo(learningWiki())
	model := &fakeLearningChat{}
	service := newLearningService(repo, model, &fakeLearningEnqueuer{})

	if graph, current, err := service.Graph(context.Background(), "kb-1"); err != nil || graph == nil || current {
		t.Fatalf("before any build: graph %v current %v err %v", graph, current, err)
	}
	graph, err := service.Ensure(context.Background(), "kb-1", model, time.Minute)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	teachable := []string{}
	for _, page := range graph.Teachable() {
		teachable = append(teachable, page.Slug)
	}
	sort.Strings(teachable)
	if got := strings.Join(teachable, ","); got != "concept/rag,concept/tokens,concept/vectors,entity/transformer" {
		t.Errorf("teachable %s", got)
	}
	// What each page teaches is kept on the page, read from its version.
	tokens, ok := repo.learning("concept/tokens")
	if !ok || len(tokens.KeyIdeas) != 2 || tokens.Version != 1 || tokens.KeyIdeas[0].Name != "切分" ||
		tokens.KeyIdeas[0].ID != "k1" {
		t.Errorf("what the tokens page teaches: %+v", tokens)
	}
	if acme, _ := repo.learning("entity/acme"); acme.Teachable || acme.Version != 1 {
		t.Errorf("a company is something to learn: %+v", acme)
	}
	if transformer, _ := repo.learning("entity/transformer"); !transformer.Teachable || len(transformer.KeyIdeas) != 1 {
		t.Errorf("what the Transformer page teaches: %+v", transformer)
	}
	// Every pair of the pages that can be learned is a stored relation.
	if len(repo.relations) != 6 {
		t.Fatalf("%d relations stored: %+v", len(repo.relations), repo.relations)
	}
	seen := map[string]bool{}
	for _, relation := range repo.relations {
		seen[relation.ID] = true
		if relation.Origin != "llm" || relation.Relation != mastery.RelationRequires || relation.Rationale == "" ||
			relation.SourceSlug == "entity/acme" || relation.TargetSlug == "entity/acme" {
			t.Errorf("relation %+v", relation)
		}
	}
	if len(seen) != 6 {
		t.Errorf("relations share an id: %v", repo.relations)
	}
	if repo.row == nil || repo.row.Status != types.WikiLearningGraphReady || repo.row.Fingerprint != graph.Fingerprint {
		t.Errorf("the row of the graph: %+v", repo.row)
	}
	if _, current, _ := service.Graph(context.Background(), "kb-1"); !current {
		t.Errorf("the graph built from the pages as they stand reads as stale")
	}

	// Reading it again asks nothing.
	asked := model.askedAbout("")
	if _, err := service.Ensure(context.Background(), "kb-1", model, time.Minute); err != nil {
		t.Fatalf("Ensure again: %v", err)
	}
	if askedAgain := model.askedAbout(""); askedAgain != asked {
		t.Errorf("a current graph was asked %d more questions", askedAgain-asked)
	}

	// The API reads the graph by layer: the material's order, as the relations
	// hold it. Transformer stands first in the material, so it needs nothing.
	shown, err := service.Describe(context.Background(), "kb-1")
	if err != nil || shown.State != "ready" || len(shown.Pages) != 4 || len(shown.Relations) != 6 {
		t.Fatalf("Describe: %+v %v", shown, err)
	}
	layers := map[string]int{}
	for _, page := range shown.Pages {
		layers[page.Slug] = page.Layer
		if page.Learning == nil {
			t.Errorf("page %s is shown without what it teaches", page.Slug)
		}
	}
	if layers["entity/transformer"] != 0 || layers["concept/tokens"] != 1 || layers["concept/vectors"] != 2 ||
		layers["concept/rag"] != 3 {
		t.Errorf("layers %v", layers)
	}
	if shown.Pages[0].Slug != "entity/transformer" || shown.Pages[0].Order != 0 {
		t.Errorf("the first page shown: %+v", shown.Pages[0])
	}
	// One call sorted the entities, four read a page, one named the relations.
	if shown.Stats == nil || shown.Stats.Calls != 6 || shown.Stats.Annotated != 4 || shown.Stats.Requires != 6 ||
		shown.Stats.Ideas != 6 || shown.Stats.Teachable != 4 {
		t.Errorf("stats %+v", shown.Stats)
	}
}

// A graph built before is what a route is cut from while the pages changed
// under it — returned at once, beside the error that says it is not up to
// date — and a build is scheduled behind it. That build reads only what
// changed: a page rewritten is annotated again, and the pages are asked about
// one another once more, as their order may have moved; a page untouched is
// not read.
func TestWikiLearningGraphBuildsWhatChanged(t *testing.T) {
	repo := newFakeLearningRepo(learningWiki())
	model := &fakeLearningChat{}
	enqueuer := &fakeLearningEnqueuer{}
	service := NewWikiLearningGraphService(repo, fakeLearningPages{}, nil, fakeLearningKnowledge{},
		fakeLearningModels{chat: model}, enqueuer, nil).(*wikiLearningGraphService)
	if _, err := service.Ensure(context.Background(), "kb-1", model, time.Minute); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	built := repo.row.Fingerprint
	repo.mu.Lock()
	repo.pages["concept/rag"].Version = 2
	repo.pages["concept/rag"].Content = "RAG 是……（重写）"
	repo.mu.Unlock()
	if _, current, _ := service.Graph(context.Background(), "kb-1"); current {
		t.Fatalf("a page rewritten did not make the graph stale")
	}

	// The route has the graph as it was built, without a question asked, and
	// what it holds is what was read before the page changed.
	asked := model.askedAbout("")
	graph, err := service.Ensure(context.Background(), "kb-1", model, time.Minute)
	if !errors.Is(err, interfaces.ErrWikiLearningGraphPending) || graph == nil {
		t.Fatalf("Ensure on a stale graph: %v %v", graph, err)
	}
	if askedAgain := model.askedAbout(""); askedAgain != asked {
		t.Errorf("a route given a stale graph waited on %d questions", askedAgain-asked)
	}
	if len(graph.Teachable()) != 4 || graph.Fingerprint == "" || graph.Fingerprint == built {
		t.Errorf("the stale graph is not the graph of the pages as they stand: %+v", graph)
	}
	if learning, _ := repo.learning("concept/rag"); learning.Version != 1 {
		t.Errorf("a stale graph was annotated while it was handed over: %+v", learning)
	}
	if len(enqueuer.tasks) != 1 || enqueuer.tasks[0].Type() != types.TypeWikiLearningGraph {
		t.Fatalf("%d builds scheduled for the changed pages, want 1", len(enqueuer.tasks))
	}

	// A build already in flight brings the graph up to date: none other is
	// scheduled beside it.
	ready := *repo.row
	repo.mu.Lock()
	repo.row.Status = types.WikiLearningGraphBuilding
	repo.mu.Unlock()
	if graph, err = service.Ensure(context.Background(), "kb-1", model, time.Minute); graph == nil ||
		!errors.Is(err, interfaces.ErrWikiLearningGraphPending) {
		t.Fatalf("Ensure while a build runs: %v %v", graph, err)
	}
	if len(enqueuer.tasks) != 1 {
		t.Errorf("%d builds scheduled while one runs", len(enqueuer.tasks))
	}
	repo.mu.Lock()
	*repo.row = ready
	repo.mu.Unlock()

	// The scheduled build reads the rewritten page and nothing else.
	payload, _ := json.Marshal(WikiLearningGraphPayload{TenantID: 7, KnowledgeBaseID: "kb-1"})
	if err := service.Handle(context.Background(), asynq.NewTask(types.TypeWikiLearningGraph, payload)); err != nil {
		t.Fatalf("the scheduled build: %v", err)
	}
	if learning, _ := repo.learning("concept/rag"); learning.Version != 2 {
		t.Errorf("the rewritten page was not read again: %+v", learning)
	}
	if learning, _ := repo.learning("concept/tokens"); learning.Version != 1 {
		t.Errorf("an untouched page's annotation moved: %+v", learning)
	}
	// The five pages that stood before, and the one read again.
	if annotated := model.askedAbout("<page>"); annotated != 5 {
		t.Errorf("%d pages were annotated over two builds, want 5", annotated)
	}
	if _, current, _ := service.Graph(context.Background(), "kb-1"); !current {
		t.Errorf("the graph built again reads as stale")
	}
	// Up to date, it is handed over as that, and nothing more is scheduled.
	if graph, err = service.Ensure(context.Background(), "kb-1", model, time.Minute); err != nil || graph == nil {
		t.Fatalf("Ensure once current: %v %v", graph, err)
	}
	if len(enqueuer.tasks) != 1 {
		t.Errorf("%d builds scheduled for a current graph", len(enqueuer.tasks))
	}
}

// A model that does not answer is a build that did not take: the row says so,
// and a route is told the graph could not be built rather than cut from one
// that was never made.
func TestWikiLearningGraphFailsWhenTheModelDoesNotAnswer(t *testing.T) {
	repo := newFakeLearningRepo(learningWiki())
	model := &fakeLearningChat{fail: errors.New("the provider is down")}
	service := newLearningService(repo, model, &fakeLearningEnqueuer{})
	_, err := service.Ensure(context.Background(), "kb-1", model, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("Ensure with a model that does not answer: %v", err)
	}
	if repo.row == nil || repo.row.Status != types.WikiLearningGraphFailed || repo.row.Error == "" {
		t.Errorf("the row does not say the build failed: %+v", repo.row)
	}
	shown, err := service.Describe(context.Background(), "kb-1")
	if err != nil || shown.State != "failed" {
		t.Errorf("Describe: %+v %v", shown, err)
	}
	// Once the model answers, the graph is built from what the pages say.
	model.fail = nil
	if _, err := service.Ensure(context.Background(), "kb-1", model, time.Minute); err != nil {
		t.Fatalf("Ensure once the model answers: %v", err)
	}
	if _, current, _ := service.Graph(context.Background(), "kb-1"); !current {
		t.Errorf("the graph built after the failure reads as stale")
	}
}

// A route that cannot wait for the build is told the graph is pending, with no
// graph to cut from — the build is scheduled to go on in the background, and
// what it wrote so far stays with the pages.
func TestWikiLearningGraphEnsureSchedulesWhatItCannotWaitFor(t *testing.T) {
	repo := newFakeLearningRepo(learningWiki())
	model := &fakeLearningChat{delay: 30 * time.Millisecond}
	enqueuer := &fakeLearningEnqueuer{}
	service := newLearningService(repo, model, enqueuer)
	graph, err := service.Ensure(context.Background(), "kb-1", model, time.Nanosecond)
	if graph != nil || !errors.Is(err, interfaces.ErrWikiLearningGraphPending) {
		t.Fatalf("Ensure: %v %v, want no graph and the graph pending", graph, err)
	}
	// The build is declared for the wiki pool, where the wiki's own model calls
	// run.
	if queue, declared := types.QueueForTaskType(types.TypeWikiLearningGraph); !declared ||
		queue != types.QueueWiki {
		t.Errorf("a learning graph build is declared for queue %q", queue)
	}
	if len(enqueuer.tasks) != 1 || enqueuer.tasks[0].Type() != types.TypeWikiLearningGraph {
		t.Fatalf("scheduled %d builds of another type", len(enqueuer.tasks))
	}
	// A build cut short does not read as one in flight.
	if repo.row != nil && repo.row.Status == types.WikiLearningGraphBuilding {
		t.Errorf("a build nobody is running reads as in flight: %+v", repo.row)
	}
}

// Builds asked of one knowledge base within a window are one scheduled build;
// the next window has an id of its own, so that a build the queue put away
// after it failed — which keeps its id — does not hold back the ones asked of
// the base since. Another base's build is its own, a build already waiting for
// an id is had rather than an error, and a queue that cannot take one is.
func TestWikiLearningGraphScheduleIsOnceAWindow(t *testing.T) {
	enqueuer := &fakeLearningEnqueuer{}
	service := newLearningService(newFakeLearningRepo(learningWiki()), &fakeLearningChat{}, enqueuer)
	clock := time.Date(2026, 12, 10, 9, 30, 20, 0, time.UTC)
	service.now = func() time.Time { return clock }
	ctx := context.Background()
	for range 2 {
		if err := service.Rebuild(ctx, "kb-1"); err != nil {
			t.Fatalf("Rebuild: %v", err)
		}
	}
	first, second := enqueuer.idOf(t, 0), enqueuer.idOf(t, 1)
	if first != second {
		t.Fatalf("two builds of one base in a window were scheduled as %q and %q", first, second)
	}
	clock = clock.Add(wikiLearningWindow)
	if err := service.Rebuild(ctx, "kb-1"); err != nil {
		t.Fatalf("Rebuild in the next window: %v", err)
	}
	if later := enqueuer.idOf(t, 2); later == first {
		t.Fatalf("the next window's build has the id of one the queue may have put away: %q", later)
	}
	if err := service.Rebuild(ctx, "kb-2"); err != nil {
		t.Fatalf("Rebuild of another base: %v", err)
	}
	if other := enqueuer.idOf(t, 3); other == enqueuer.idOf(t, 2) {
		t.Fatalf("two bases share a build: %q", other)
	}
	enqueuer.err = asynq.ErrTaskIDConflict
	if err := service.Rebuild(ctx, "kb-1"); err != nil {
		t.Fatalf("Rebuild while a build of the window is waiting: %v", err)
	}
	enqueuer.err = errors.New("the queue is down")
	if err := service.Rebuild(ctx, "kb-1"); err == nil {
		t.Fatalf("a queue that cannot take the build was not an error")
	}
}

// A wiki that finished converging is a graph to bring up to date, scheduled
// once per base; a finalize of no base schedules nothing.
func TestWikiLearningGraphFollowsFinalize(t *testing.T) {
	enqueuer := &fakeLearningEnqueuer{}
	service := newLearningService(newFakeLearningRepo(learningWiki()), &fakeLearningChat{}, enqueuer)
	payload, _ := json.Marshal(WikiLearningGraphPayload{
		TenantID: 7, KnowledgeBaseID: "kb-1", Language: "Chinese (Simplified)",
	})
	service.FollowFinalize(context.Background(), payload)
	service.FollowFinalize(context.Background(), []byte(`{"language":"English"}`))
	if len(enqueuer.tasks) != 1 {
		t.Fatalf("%d builds scheduled, want 1", len(enqueuer.tasks))
	}
	if enqueuer.tasks[0].Type() != types.TypeWikiLearningGraph {
		t.Errorf("scheduled a %s", enqueuer.tasks[0].Type())
	}
	// The wiki's language reaches the build as a code the prompts are written
	// by, not as the name the wiki keeps.
	if wikiLearningLanguage(context.Background(), "Chinese (Traditional)") != "zh-TW" ||
		wikiLearningLanguage(context.Background(), "english") != "english" {
		t.Errorf("the language of a build")
	}
}

// A scheduled build runs on the wiki's queue and builds the graph by the
// workspace's utility model; what a route asks beside the goal is what the
// wiki's search finds on it.
func TestWikiLearningGraphHandleBuilds(t *testing.T) {
	repo := newFakeLearningRepo(learningWiki())
	model := &fakeLearningChat{}
	service := NewWikiLearningGraphService(repo, fakeLearningPages{found: []*types.WikiPage{
		{Slug: "entity/acme"}, {Slug: "concept/rag"}, {Slug: "concept/unheard-of"},
	}}, nil, fakeLearningKnowledge{}, fakeLearningModels{chat: model}, &fakeLearningEnqueuer{}, nil)
	payload, _ := json.Marshal(WikiLearningGraphPayload{TenantID: 7, KnowledgeBaseID: "kb-1"})
	if err := service.Handle(context.Background(), asynq.NewTask(types.TypeWikiLearningGraph, payload)); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if repo.row == nil || repo.row.Status != types.WikiLearningGraphReady || repo.row.TenantID != 7 {
		t.Errorf("the row of the graph: %+v", repo.row)
	}
	graph, current, err := service.Graph(context.Background(), "kb-1")
	if err != nil || !current {
		t.Fatalf("Graph after a scheduled build: %v %v", current, err)
	}
	candidates, _ := service.Candidates(context.Background(), "kb-1", "RAG", graph, 5)
	if strings.Join(candidates, ",") != "concept/rag" {
		t.Errorf("candidates %v", candidates)
	}
}

// fakeLearningModels is the model service: one chat model, the workspace's.
type fakeLearningModels struct {
	interfaces.ModelService
	chat chat.Chat
}

func (f fakeLearningModels) ListModels(context.Context) ([]*types.Model, error) {
	return []*types.Model{{ID: "model-learning", Type: types.ModelTypeKnowledgeQA,
		Status: types.ModelStatusActive, DefaultFor: []string{"Utility"}}}, nil
}

func (f fakeLearningModels) GetChatModel(context.Context, string) (chat.Chat, error) {
	return f.chat, nil
}

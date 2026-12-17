package service

// A build too large for one task: the task keeps what it answered and hands
// the rest to the task that follows it, which asks only that. Meanwhile a route
// is cut from the graph as it was last built — and, where nothing was built
// whole yet, from what the pages say. And what a reply to the model is allowed.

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

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// clockedLearningChat is the model a build asks where every relation call
// spends the task's budget: a build that has more calls than its budget pays
// for hands the rest on. A page whose content was rewritten is read as teaching
// something else, so that the calls that show it are not the calls answered
// before.
type clockedLearningChat struct {
	mu    sync.Mutex
	clock time.Time
	// cost is how much of the task's budget one relation call spends.
	cost      time.Duration
	asked     []string
	relations int
}

func (f *clockedLearningChat) Chat(_ context.Context, messages []chat.Message, _ *chat.ChatOptions,
) (*types.ChatResponse, error) {
	prompt := messages[len(messages)-1].Content
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, prompt)
	switch {
	case strings.Contains(prompt, "<page>"):
		idea := "要点"
		if strings.Contains(prompt, "（重写）") {
			idea = "重写后的要点"
		}
		return &types.ChatResponse{
			Content: `{"teachable":true,"key_ideas":[{"name":"` + idea + `","type":"concept"}]}`,
		}, nil
	case strings.Contains(prompt, `{"teachable":["slug"`):
		return &types.ChatResponse{Content: `{"teachable":[]}`}, nil
	}
	f.clock = f.clock.Add(f.cost)
	f.relations++
	return &types.ChatResponse{Content: learningRelationsJSON(prompt)}, nil
}

func (f *clockedLearningChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	return nil, fmt.Errorf("a build is never streamed")
}

func (f *clockedLearningChat) GetModelName() string { return "the model that reads pages" }
func (f *clockedLearningChat) GetModelID() string   { return "model-learning" }

// now is the clock as the calls spent it.
func (f *clockedLearningChat) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.clock
}

// spend sets how much of the task's budget one relation call spends from now
// on.
func (f *clockedLearningChat) spend(cost time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cost = cost
}

// calls is how many calls of every kind were made.
func (f *clockedLearningChat) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked)
}

// relationCalls is how many relation calls were made.
func (f *clockedLearningChat) relationCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.relations
}

// relationPromptsSince is the relation calls made after the first n calls of
// every kind.
func (f *clockedLearningChat) relationPromptsSince(n int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	prompts := []string{}
	for _, prompt := range f.asked[min(n, len(f.asked)):] {
		if strings.Contains(prompt, "<pages>") {
			prompts = append(prompts, prompt)
		}
	}
	return prompts
}

// newClockedLearningService is a graph service whose clock is its model's, so
// that a build's budget is spent by the calls it makes, and which asks one call
// at a time.
func newClockedLearningService(repo *fakeLearningRepo, model *clockedLearningChat,
	enqueuer *fakeLearningEnqueuer, pending *fakeLearningPending,
) *wikiLearningGraphService {
	service := NewWikiLearningGraphService(repo, fakeLearningPages{},
		fakeLearningKB{config: &types.WikiConfig{IngestMapParallel: 1, IngestReduceParallel: 1}},
		fakeLearningKnowledge{}, fakeLearningModels{chat: model}, enqueuer, pending, nil).(*wikiLearningGraphService)
	service.now = model.now
	// The row is told how far the build has got when the build says its last
	// word on it; the heartbeat has nothing to add in a test.
	service.progressEvery = time.Hour
	ids := 0
	service.newID = func() string {
		ids++
		return fmt.Sprintf("relation-%d", ids)
	}
	return service
}

// shownBy is how many of the relation calls a build kept show each page.
func shownBy(batches map[string]*types.WikiLearningBatch) map[string]int {
	shown := map[string]int{}
	for _, batch := range batches {
		pages := []string{}
		if json.Unmarshal(batch.Pages, &pages) != nil {
			continue
		}
		for _, slug := range pages {
			shown[slug]++
		}
	}
	return shown
}

func TestWikiLearningGraphHandsOnWhatOneTaskCannotFinish(t *testing.T) {
	repo := newFakeLearningRepo(wideLearningWiki(40))
	model := &clockedLearningChat{clock: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	model.spend(wikiLearningRunBudget)
	enqueuer := &fakeLearningEnqueuer{}
	pending := &fakeLearningPending{}
	service := newClockedLearningService(repo, model, enqueuer, pending)
	ctx := context.Background()
	payload, _ := json.Marshal(WikiLearningGraphPayload{TenantID: 7, KnowledgeBaseID: "kb-1"})
	// ask is what a change to the base's files leads to: a note that its graph
	// is due, the pass that follows the document claiming the note and asking
	// for a build, and the build's first task. It answers for the task at n.
	ask := func(n int) {
		t.Helper()
		markLearningGraphDue(ctx, pending, 7, "kb-1")
		service.FollowFinalize(ctx, payload)
		require.Greater(t, len(enqueuer.tasks), n, "the pass asked for no build")
		require.NoError(t, service.Handle(ctx,
			asynq.NewTask(types.TypeWikiLearningGraph, enqueuer.tasks[n].Payload())))
	}
	// goOn is the task that the build whose first task is at n handed on to, as
	// the queue holds it.
	goOn := func(n int) *asynq.Task {
		t.Helper()
		require.Greater(t, len(enqueuer.tasks), n+1, "the build handed nothing on")
		return asynq.NewTask(types.TypeWikiLearningGraph, enqueuer.tasks[n+1].Payload())
	}

	// The first task reads every page, and answers one relation call — of the
	// several the pages are shown in — before its budget is spent.
	ask(0)
	require.Equal(t, 1, model.relationCalls())
	kept, answered := repo.keptCalls()
	require.Equal(t, 1, kept, "a call answered was not kept as it was answered")
	require.Equal(t, kept, answered)
	// The row says a build is running, and how far it has got.
	require.Equal(t, types.WikiLearningGraphBuilding, repo.row.Status)
	progress := repo.progress()
	require.NotNil(t, progress, "a build in flight does not say how far it has got")
	require.Equal(t, types.WikiLearningPhaseRelations, progress.Phase)
	require.Equal(t, 1, progress.Done)
	total := progress.Total
	require.Greater(t, total, 1, "the build had nothing to hand on")
	// One task is left to go on with, at once, under an id of its own.
	require.Len(t, enqueuer.tasks, 2)
	id := enqueuer.idOf(t, 1)
	require.True(t, strings.HasPrefix(id, types.TypeWikiLearningGraph+":continue:kb-1:"), "handed on as %q", id)
	for _, opt := range enqueuer.opts[1] {
		require.NotEqual(t, asynq.ProcessInOpt, opt.Type(), "the rest of the build was put off")
	}
	// The note the pass claimed is gone: nothing stands to ask for the build
	// again before the base's files change.
	require.Zero(t, pending.notes("kb-1"))
	// A route designed meanwhile is cut from what the pages say, and told the
	// graph is not built yet.
	asked := model.calls()
	graph, standing, err := service.RouteGraph(ctx, "kb-1")
	require.NoError(t, err)
	require.NotNil(t, graph)
	require.Equal(t, types.MasteryLearningGraphPending, standing)
	require.Len(t, graph.Teachable(), 40)
	require.Empty(t, graph.Relations, "a route was given relations no call named")
	require.Equal(t, asked, model.calls(), "a route asked the model")

	// The task that follows asks only what is left.
	model.spend(0)
	require.NoError(t, service.Handle(ctx, goOn(0)))
	require.Equal(t, total, model.relationCalls())
	kept, answered = repo.keptCalls()
	require.Equal(t, total, kept)
	require.Equal(t, kept, answered)
	require.Equal(t, types.WikiLearningGraphReady, repo.row.Status)
	require.NotNil(t, repo.row.BuiltAt)
	require.Nil(t, repo.progress(), "a graph built whole still says how far its build has got")
	_, current, err := service.Graph(ctx, "kb-1")
	require.NoError(t, err)
	require.True(t, current)
	require.Len(t, enqueuer.tasks, 2, "a build that was finished handed on again")

	// A page shown by two of the calls is rewritten: both calls are new, and
	// the one task's budget pays for one of them. The graph built whole before
	// stays what a route is cut from meanwhile, with when it was built.
	repo.mu.Lock()
	shown := shownBy(repo.batches)
	rewritten := ""
	for _, slug := range sortedSlugs(shown) {
		if shown[slug] >= 2 {
			rewritten = slug
			break
		}
	}
	require.NotEmpty(t, rewritten, "no page is shown by two relation calls")
	repo.pages[rewritten].Version = 2
	repo.pages[rewritten].Content = "……（重写）"
	repo.mu.Unlock()
	built := *repo.row.BuiltAt
	model.spend(wikiLearningRunBudget)
	before := model.calls()
	ask(2)
	require.Equal(t, types.WikiLearningGraphBuilding, repo.row.Status)
	require.NotNil(t, repo.row.BuiltAt, "a build in flight unmade when the graph was built")
	require.True(t, repo.row.BuiltAt.Equal(built), "a build in flight moved when the graph was built: %s, then %s",
		built, *repo.row.BuiltAt)
	graph, standing, err = service.RouteGraph(ctx, "kb-1")
	require.NoError(t, err)
	require.Equal(t, types.MasteryLearningGraphStale, standing)
	require.NotEmpty(t, graph.Relations, "a route was given a graph without the relations built before")
	require.Len(t, enqueuer.tasks, 4)
	// The task that follows finishes it.
	model.spend(0)
	require.NoError(t, service.Handle(ctx, goOn(2)))
	// Every call the build made is a new one, shown the rewritten page, and
	// asked once.
	askedInBuild := model.relationPromptsSince(before)
	require.Len(t, askedInBuild, shown[rewritten])
	distinct := map[string]bool{}
	for _, prompt := range askedInBuild {
		require.Contains(t, prompt, rewritten)
		distinct[prompt] = true
	}
	require.Len(t, distinct, len(askedInBuild), "a call was asked twice")
	kept, answered = repo.keptCalls()
	require.Equal(t, total, kept, "a call no build would make was kept")
	require.Equal(t, kept, answered)
	_, current, err = service.Graph(ctx, "kb-1")
	require.NoError(t, err)
	require.True(t, current)
}

// sortedSlugs is the keys of a map, sorted.
func sortedSlugs(counts map[string]int) []string {
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// budgetLearningChat is the model a build asks, keeping what each of its
// accepted replies was allowed, and refusing as a provider does a budget above
// its ceiling — every budget, for a ceiling below zero.
type budgetLearningChat struct {
	fakeLearningChat
	mu      sync.Mutex
	ceiling int
	asked   []int
	refused int
}

func (f *budgetLearningChat) Chat(ctx context.Context, messages []chat.Message, options *chat.ChatOptions,
) (*types.ChatResponse, error) {
	f.mu.Lock()
	refuse := f.ceiling != 0 && options.MaxTokens > f.ceiling
	if refuse {
		f.refused++
	} else {
		f.asked = append(f.asked, options.MaxTokens)
	}
	f.mu.Unlock()
	if refuse {
		return nil, fmt.Errorf("API request failed with status 400: InvalidParameter: max_tokens must be less "+
			"than or equal to %d", f.ceiling)
	}
	return f.fakeLearningChat.Chat(ctx, messages, options)
}

// allowed is the widest budget an accepted call was allowed, and the narrowest.
func (f *budgetLearningChat) allowed() (widest, narrowest int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	widest, narrowest = 0, 1<<30
	for _, asked := range f.asked {
		widest = max(widest, asked)
		narrowest = min(narrowest, asked)
	}
	return widest, narrowest
}

// What a reply is allowed is the model's own maximum, as it declares it; a
// model that declares none is allowed a wide budget, as a reasoning model
// spends part of its budget before its answer. A provider that refuses the
// budget is asked again within the fallback, and allowed that from then on.
func TestWikiLearningGraphAsksWithinTheModelsMaximum(t *testing.T) {
	build := func(model *budgetLearningChat, declared int) {
		service := NewWikiLearningGraphService(newFakeLearningRepo(learningWiki()), fakeLearningPages{},
			fakeLearningKB{}, fakeLearningKnowledge{}, fakeLearningModels{chat: model, declared: declared},
			&fakeLearningEnqueuer{}, nil, nil)
		require.NoError(t, service.Handle(context.Background(), scheduledLearningBuild(t, 7, "kb-1")))
	}

	declared := &budgetLearningChat{}
	build(declared, 131072)
	widest, narrowest := declared.allowed()
	require.Equal(t, 131072, widest)
	require.Equal(t, 131072, narrowest, "a call was allowed less than the model's maximum")
	require.Zero(t, declared.refused)

	undeclared := &budgetLearningChat{}
	build(undeclared, 0)
	widest, narrowest = undeclared.allowed()
	require.Equal(t, wikiLearningWideTokens, widest)
	require.Equal(t, wikiLearningWideTokens, narrowest)
	require.Zero(t, undeclared.refused)

	// The first call of the build is the one that sorts the pages, allowed the
	// annotation budget when the provider refuses the wide one; every call
	// after it is allowed that.
	tight := &budgetLearningChat{ceiling: wikiLearningRelationTokens}
	build(tight, 0)
	require.Equal(t, 1, tight.refused, "a provider that refused the budget was asked again more than once")
	widest, narrowest = tight.allowed()
	require.Equal(t, wikiLearningAnnotationTokens, widest, "the provider's refusal did not narrow what was allowed")
	require.Equal(t, wikiLearningAnnotationTokens, narrowest)

	// A provider that refuses every budget is a build that did not take, and
	// not one that asked forever.
	blind := &budgetLearningChat{ceiling: -1}
	service := NewWikiLearningGraphService(newFakeLearningRepo(learningWiki()), fakeLearningPages{},
		fakeLearningKB{}, fakeLearningKnowledge{}, fakeLearningModels{chat: blind}, &fakeLearningEnqueuer{}, nil, nil)
	require.ErrorIs(t, service.Handle(context.Background(), scheduledLearningBuild(t, 7, "kb-1")),
		errWikiLearningGraphUnanswered)
	require.Less(t, blind.refused, 20, "a provider refusing every budget was asked %d times", blind.refused)
}

// refusedBudget reads a provider's refusal of the completion budget off its
// error, whatever the field the provider names it by — and nothing else off it.
func TestRefusedBudget(t *testing.T) {
	for _, message := range []string{
		"max_tokens must be less than or equal to 8192",
		"InvalidParameter: max_completion_tokens: must be <= 8192",
		"status 400: max_output_tokens: Unsupported value: 65536",
	} {
		require.True(t, refusedBudget(fmt.Errorf("API request failed with status 400: %s", message)), message)
	}
	for _, message := range []string{
		"the provider is busy",
		"context deadline exceeded",
		"status 400: InvalidParameter: messages: field required",
	} {
		require.False(t, refusedBudget(errors.New(message)), message)
	}
}

// What a run has counted is read outside its lock: a heartbeat writes the row
// from a snapshot while the calls go on counting. The snapshot is the
// heartbeat's own — it does not move as the run does.
func TestLearningRunSnapshotIsItsCallerOwn(t *testing.T) {
	run := &learningRun{}
	at := time.Date(2026, 12, 17, 21, 0, 0, 0, time.UTC)
	run.inPhase(types.WikiLearningPhaseRelations, 0, 3, at)
	before, calls := run.snapshot()
	require.Empty(t, calls)

	run.keep(&types.WikiLearningBatch{Key: "a", Answered: true})
	run.counted(func(stats *types.WikiLearningGraphStats) { stats.Calls++ })
	after, calls := run.snapshot()
	require.Equal(t, 1, after.Progress.Done)
	require.Equal(t, 1, after.Calls)
	require.Len(t, calls, 1)
	require.Zero(t, before.Progress.Done, "a snapshot taken before a call was answered moved with the run")
	require.Zero(t, before.Calls)
	require.Equal(t, at, before.Progress.At)
}

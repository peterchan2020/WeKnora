package service

// A build that follows the wiki: what it asks once the graph is current, what
// a base that switched its graph off is asked, how many calls it makes at
// once, what it does about a call that failed and about a build in flight.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// fakeLearningKB is the knowledge base a graph belongs to, with its wiki on.
type fakeLearningKB struct {
	interfaces.KnowledgeBaseService
	config *types.WikiConfig
}

func (k fakeLearningKB) GetKnowledgeBaseByIDOnly(context.Context, string) (*types.KnowledgeBase, error) {
	return &types.KnowledgeBase{
		ID:               "kb-1",
		TenantID:         7,
		IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
		WikiConfig:       k.config,
	}, nil
}

// wideLearningWiki is more pages than one relation call is shown, every one of
// them something to learn.
func wideLearningWiki(pages int) []learningPageFixture {
	fixtures := make([]learningPageFixture, 0, pages)
	for index := range pages {
		fixtures = append(fixtures, learningPageFixture{
			fmt.Sprintf("concept/page-%03d", index), fmt.Sprintf("第 %d 页", index),
			types.WikiPageTypeConcept, nil, "……",
		})
	}
	return fixtures
}

// countedLearningChat is the model a build asks: it counts how many calls of
// each kind are in flight at once, and fails as many relation calls as told, and
// every relation call that shows a page it is told to be blind to. A call is
// held until as many of its kind as the build is expected to make at once are in
// flight, or a while has passed — the last calls of a phase have no more to
// gather — so that the peak read off it does not depend on how fast the machine
// schedules the calls.
type countedLearningChat struct {
	fakeLearningChat
	// gatherPages and gatherRelations are how many calls of each kind the
	// build is expected to make at once; zero holds nothing.
	gatherPages, gatherRelations int
	// missRelations is how many relation calls are left to fail.
	missRelations int
	// blindTo is the slug of a page every relation call that shows it fails on.
	blindTo string

	mu            sync.Mutex
	pages         int
	relations     int
	made          int
	peakPages     int
	peakRelations int
}

func (f *countedLearningChat) Chat(_ context.Context, messages []chat.Message, _ *chat.ChatOptions,
) (*types.ChatResponse, error) {
	prompt := messages[len(messages)-1].Content
	ofPage := strings.Contains(prompt, "<page>")
	inFlight, peak, gather := &f.relations, &f.peakRelations, f.gatherRelations
	if ofPage {
		inFlight, peak, gather = &f.pages, &f.peakPages, f.gatherPages
	}
	f.mu.Lock()
	*inFlight++
	*peak = max(*peak, *inFlight)
	if !ofPage {
		f.made++
	}
	blind := !ofPage && f.blindTo != "" && strings.Contains(prompt, f.blindTo)
	if !ofPage && (f.missRelations > 0 || blind) {
		if !blind {
			f.missRelations--
		}
		*inFlight--
		f.mu.Unlock()
		return nil, errors.New("the provider is busy")
	}
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		*inFlight--
		f.mu.Unlock()
	}()
	for deadline := time.Now().Add(250 * time.Millisecond); ; time.Sleep(time.Millisecond) {
		f.mu.Lock()
		gathered := *inFlight >= gather
		f.mu.Unlock()
		if gathered || !time.Now().Before(deadline) {
			break
		}
	}
	if ofPage {
		return &types.ChatResponse{Content: `{"teachable":true,"key_ideas":[{"name":"要点","type":"concept"}]}`}, nil
	}
	return &types.ChatResponse{Content: learningRelationsJSON(prompt)}, nil
}

// relationCalls is how many relation calls were made, failed ones included.
func (f *countedLearningChat) relationCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.made
}

// newFollowingLearningService is a graph service that knows the base it builds
// for and the model that base's wiki is kept with.
func newFollowingLearningService(repo *fakeLearningRepo, model chat.Chat, base interfaces.KnowledgeBaseService,
	enqueuer *fakeLearningEnqueuer,
) *wikiLearningGraphService {
	service := NewWikiLearningGraphService(repo, fakeLearningPages{}, base, fakeLearningKnowledge{},
		fakeLearningModels{chat: model}, enqueuer, nil, nil).(*wikiLearningGraphService)
	ids := 0
	service.newID = func() string {
		ids++
		return fmt.Sprintf("relation-%d", ids)
	}
	return service
}

// scheduledLearningBuild is a build of a knowledge base's graph as it is put on
// the wiki queue.
func scheduledLearningBuild(t *testing.T, tenantID uint64, kbID string) *asynq.Task {
	t.Helper()
	payload, err := json.Marshal(WikiLearningGraphPayload{TenantID: tenantID, KnowledgeBaseID: kbID})
	require.NoError(t, err)
	return asynq.NewTask(types.TypeWikiLearningGraph, payload)
}

// A build asked for over a graph that is already current asks the model
// nothing and writes nothing: a wiki that finished changing without touching a
// page costs no calls.
func TestWikiLearningGraphStaysWhenItIsCurrent(t *testing.T) {
	repo := newFakeLearningRepo(learningWiki())
	model := &fakeLearningChat{}
	service := newFollowingLearningService(repo, model, fakeLearningKB{}, &fakeLearningEnqueuer{})
	ctx := context.Background()
	require.NoError(t, service.Handle(ctx, scheduledLearningBuild(t, 7, "kb-1")))
	asked, built := model.askedAbout(""), *repo.row.BuiltAt

	require.NoError(t, service.Handle(ctx, scheduledLearningBuild(t, 7, "kb-1")))
	if askedAgain := model.askedAbout(""); askedAgain != asked {
		t.Errorf("a current graph was asked %d more questions", askedAgain-asked)
	}
	if !repo.row.BuiltAt.Equal(built) {
		t.Errorf("the row of a current graph was written again: built at %s, then %s", built, *repo.row.BuiltAt)
	}
}

// A base switches its learning graph off in its wiki configuration: no route is
// cut from it, none is built of its pages by any road, and a build asked for
// before the switch was turned off builds nothing. A configuration saved before
// the switch existed keeps its graph.
func TestWikiLearningGraphSwitchedOff(t *testing.T) {
	off := false
	repo := newFakeLearningRepo(learningWiki())
	model := &fakeLearningChat{}
	enqueuer := &fakeLearningEnqueuer{}
	pending := &fakeLearningPending{}
	ctx := context.Background()
	before := newFollowingLearningService(repo, model, fakeLearningKB{}, enqueuer)
	after := newFollowingLearningService(repo, model, fakeLearningKB{config: &types.WikiConfig{LearningGraph: &off}},
		enqueuer)
	after.pending = pending
	require.NoError(t, before.Handle(ctx, scheduledLearningBuild(t, 7, "kb-1")))
	asked := model.askedAbout("")

	if graph, current, err := after.Graph(ctx, "kb-1"); err != nil || graph != nil || current {
		t.Errorf("Graph of a base with the graph off: %v %v %v", graph, current, err)
	}
	if graph, standing, err := after.RouteGraph(ctx, "kb-1"); err != nil || graph != nil || standing != "" {
		t.Errorf("RouteGraph of a base with the graph off: %v %q %v", graph, standing, err)
	}
	shown, err := after.Describe(ctx, "kb-1")
	require.NoError(t, err)
	if shown.State != "disabled" || len(shown.Pages) != 0 || len(shown.Relations) != 0 || shown.BuiltAt != nil {
		t.Errorf("a base with the graph off reads as built: %+v", shown)
	}
	markLearningGraphDue(ctx, pending, 7, "kb-1")
	after.FollowFinalize(ctx, scheduledLearningBuild(t, 7, "kb-1").Payload())
	// A build asked for before the switch was turned off builds nothing, and
	// the note that said the graph was due is not left standing.
	require.NoError(t, after.Handle(ctx, scheduledLearningBuild(t, 7, "kb-1")))
	if len(enqueuer.tasks) != 0 {
		t.Errorf("%d builds scheduled for a base with the graph off", len(enqueuer.tasks))
	}
	if notes := pending.notes("kb-1"); notes != 0 {
		t.Errorf("%d notes stand that the graph of a base with the graph off is due", notes)
	}
	if askedAgain := model.askedAbout(""); askedAgain != asked {
		t.Errorf("a base with the graph off was asked %d questions", askedAgain-asked)
	}

	if _, current, err := before.Graph(ctx, "kb-1"); err != nil || !current {
		t.Errorf("a configuration saved before the switch existed lost its graph: current %v %v", current, err)
	}
}

// How many calls a build makes at once is the wiki's own fan-out, read off the
// base's configuration: the calls that read its pages run as the Map phase of
// an ingest batch, the calls that label the relations as its Reduce phase.
func TestWikiLearningGraphFollowsTheWikiFanOut(t *testing.T) {
	// build is one build of a wide wiki, its model told to gather as many
	// calls of each kind as the configuration lets it make at once.
	build := func(config *types.WikiConfig, gatherPages, gatherRelations int) *countedLearningChat {
		model := &countedLearningChat{gatherPages: gatherPages, gatherRelations: gatherRelations}
		service := newFollowingLearningService(newFakeLearningRepo(wideLearningWiki(40)), model,
			fakeLearningKB{config: config}, &fakeLearningEnqueuer{})
		require.NoError(t, service.Handle(context.Background(), scheduledLearningBuild(t, 7, "kb-1")))
		return model
	}

	tuned := build(&types.WikiConfig{IngestMapParallel: 3, IngestReduceParallel: 2}, 3, 2)
	if tuned.peakPages != 3 || tuned.peakRelations != 2 {
		t.Errorf("a build told 3 and 2 asked %d pages and %d relations at once", tuned.peakPages, tuned.peakRelations)
	}
	serial := build(&types.WikiConfig{IngestMapParallel: 1, IngestReduceParallel: 1}, 1, 1)
	if serial.peakPages != 1 || serial.peakRelations != 1 {
		t.Errorf("a build told 1 and 1 asked %d pages and %d relations at once", serial.peakPages, serial.peakRelations)
	}
	// A base that leaves the parallelism unset gets the wiki's own default.
	unset := build(nil, types.DefaultWikiIngestParallel, types.DefaultWikiIngestParallel)
	if unset.peakPages != types.DefaultWikiIngestParallel || unset.peakRelations < 2 ||
		unset.peakRelations > types.DefaultWikiIngestParallel {
		t.Errorf("a build of an unset base asked %d pages and %d relations at once, want %d pages and between 2 "+
			"and %d relations", unset.peakPages, unset.peakRelations, types.DefaultWikiIngestParallel,
			types.DefaultWikiIngestParallel)
	}
}

// A relation call that fails is asked again at once, in the same task, and
// nothing else is: the graph is built whole, with every call answered.
func TestWikiLearningGraphAsksAgainWhatACallMissed(t *testing.T) {
	repo := newFakeLearningRepo(wideLearningWiki(40))
	model := &countedLearningChat{missRelations: 1}
	service := newFollowingLearningService(repo, model, fakeLearningKB{}, &fakeLearningEnqueuer{})
	ctx := context.Background()
	require.NoError(t, service.Handle(ctx, scheduledLearningBuild(t, 7, "kb-1")))
	require.Equal(t, types.WikiLearningGraphReady, repo.row.Status)
	if _, current, err := service.Graph(ctx, "kb-1"); err != nil || !current {
		t.Errorf("a graph whose one failed call was asked again reads as stale: %v %v", current, err)
	}
	shown, err := service.Describe(ctx, "kb-1")
	require.NoError(t, err)
	if shown.State != "ready" || shown.Stats == nil || shown.Stats.Missed != 0 {
		t.Errorf("the graph a call of which failed once: state %q stats %+v", shown.State, shown.Stats)
	}
	kept, answered := repo.keptCalls()
	if kept != 3 || answered != kept || model.relationCalls() != kept+1 {
		t.Errorf("%d relation calls made, %d kept and %d answered: want the plan's 3 kept and answered, and the "+
			"one that failed made again", model.relationCalls(), kept, answered)
	}
}

// A relation call that fails again is missed, and only that: the graph is built
// from what the other calls answered, and reads as stale — the next build asks
// for the call that was missed, and for nothing else, and the graph is current
// once it answers. A model that answers nothing is a build that did not take.
func TestWikiLearningGraphMissesOnlyWhatACallFailedToRead(t *testing.T) {
	repo := newFakeLearningRepo(wideLearningWiki(40))
	model := &countedLearningChat{blindTo: "concept/page-000"}
	service := newFollowingLearningService(repo, model, fakeLearningKB{}, &fakeLearningEnqueuer{})
	ctx := context.Background()
	require.NoError(t, service.Handle(ctx, scheduledLearningBuild(t, 7, "kb-1")))
	require.Equal(t, types.WikiLearningGraphReady, repo.row.Status)
	if _, current, err := service.Graph(ctx, "kb-1"); err != nil || current {
		t.Errorf("a graph a call of which failed again reads as current: %v %v", current, err)
	}
	shown, err := service.Describe(ctx, "kb-1")
	require.NoError(t, err)
	if shown.State != "stale" || shown.Stats == nil || shown.Stats.Missed != 1 {
		t.Errorf("the graph a call of which failed again: state %q stats %+v", shown.State, shown.Stats)
	}
	// The call was made twice — asked again in the same task — and nothing is
	// kept of it.
	kept, answered := repo.keptCalls()
	if kept != 2 || answered != kept || model.relationCalls() != 4 {
		t.Errorf("%d relation calls made, %d kept and %d answered: want 4 made, 2 kept and both answered",
			model.relationCalls(), kept, answered)
	}

	// The build that follows asks for the one call that was missed.
	model.blindTo = ""
	require.NoError(t, service.Handle(ctx, scheduledLearningBuild(t, 7, "kb-1")))
	if model.relationCalls() != 5 {
		t.Errorf("the build after one was missed made %d relation calls in all, want 5", model.relationCalls())
	}
	if _, current, err := service.Graph(ctx, "kb-1"); err != nil || !current {
		t.Errorf("the graph built again with the missed call answered reads as stale: %v %v", current, err)
	}

	// A model that answers none of them: the build did not take.
	downRepo := newFakeLearningRepo(wideLearningWiki(40))
	down := newFollowingLearningService(downRepo, &countedLearningChat{blindTo: "concept/page-"},
		fakeLearningKB{}, &fakeLearningEnqueuer{})
	err = down.Handle(ctx, scheduledLearningBuild(t, 7, "kb-1"))
	require.ErrorIs(t, err, errWikiLearningGraphUnanswered)
	require.Equal(t, types.WikiLearningGraphFailed, downRepo.row.Status)
}

// A build that finds another running for the same base does not go away as if
// that one would bring the graph up to date — it may have read its pages before
// whatever asked for this one. One build is left waiting for later.
func TestWikiLearningGraphLeavesABuildWaitingForOneInFlight(t *testing.T) {
	repo := newFakeLearningRepo(learningWiki())
	model := &fakeLearningChat{}
	enqueuer := &fakeLearningEnqueuer{}
	service := newFollowingLearningService(repo, model, fakeLearningKB{}, enqueuer)
	service.liteLocks.Store("kb-1", struct{}{})

	require.NoError(t, service.Handle(context.Background(), scheduledLearningBuild(t, 7, "kb-1")))
	require.Zero(t, model.askedAbout(""), "a build was made while another held the base")
	require.Len(t, enqueuer.tasks, 1, "the build another kept waiting was dropped")
	require.Equal(t, types.TypeWikiLearningGraph, enqueuer.tasks[0].Type())
	// Under an id of its own, so that it is not taken for a build of the
	// window, and after a while.
	id := enqueuer.idOf(t, 0)
	require.True(t, strings.HasPrefix(id, types.TypeWikiLearningGraph+":recheck:kb-1:"), "left waiting as %q", id)
	var delay time.Duration
	for _, opt := range enqueuer.opts[0] {
		if opt.Type() == asynq.ProcessInOpt {
			delay, _ = opt.Value().(time.Duration)
		}
	}
	require.Equal(t, wikiLearningRecheckDelay, delay)
	var left WikiLearningGraphPayload
	require.NoError(t, json.Unmarshal(enqueuer.tasks[0].Payload(), &left))
	require.Equal(t, WikiLearningGraphPayload{TenantID: 7, KnowledgeBaseID: "kb-1"}, left)
}


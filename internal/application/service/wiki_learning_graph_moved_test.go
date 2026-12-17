package service

// A build under a wiki that does not stand still. The graph is a snapshot of
// the base's files, and a relation call stands for as long as what it was
// shown has not changed: a build that keeps reading while the wiki is written
// to answers, over and over, calls the next build finds stale. So the wiki is
// read again while a build runs, and one that changed under it is set aside
// and taken up once it stands still.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// delayed is whether the n-th build scheduled was put off for as long as said.
func (f *fakeLearningEnqueuer) delayed(t *testing.T, n int, delay time.Duration) bool {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, opt := range f.opts[n] {
		if opt.Type() == asynq.ProcessInOpt {
			by, ok := opt.Value().(time.Duration)
			return ok && by == delay
		}
	}
	return false
}

// waiting is the task that takes up a build set aside, as the queue holds it.
func (f *fakeLearningEnqueuer) waiting(t *testing.T, n int) *asynq.Task {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	require.Greater(t, len(f.tasks), n, "the build set aside asked for no task to take it up")
	return asynq.NewTask(types.TypeWikiLearningGraph, f.tasks[n].Payload())
}

// movingLearningChat is the model a build asks where the third relation call
// finds the wiki written to under the build — as a finalize pass writes it,
// touching a page without rewriting it — and then waits to be ended.
type movingLearningChat struct {
	fakeLearningChat
	repo    *fakeLearningRepo
	written time.Time
	mu      sync.Mutex
	prompts []string
	ended   int
}

func (f *movingLearningChat) Chat(ctx context.Context, messages []chat.Message, options *chat.ChatOptions,
) (*types.ChatResponse, error) {
	prompt := messages[len(messages)-1].Content
	if strings.Contains(prompt, "<page>") {
		return &types.ChatResponse{
			Content: `{"teachable":true,"key_ideas":[{"name":"要点","type":"concept"}]}`,
		}, nil
	}
	if !relationCall(prompt) {
		return f.fakeLearningChat.Chat(ctx, messages, options)
	}
	f.mu.Lock()
	f.prompts = append(f.prompts, prompt)
	nth := len(f.prompts)
	f.mu.Unlock()
	if nth != 3 {
		return &types.ChatResponse{Content: learningRelationsJSON(prompt)}, nil
	}
	// The wiki is written to under the build, and the call in flight waits to
	// be ended.
	f.repo.mu.Lock()
	f.repo.pages["concept/page-007"].UpdatedAt = f.written
	f.repo.mu.Unlock()
	<-ctx.Done()
	f.mu.Lock()
	f.ended++
	f.mu.Unlock()
	return nil, ctx.Err()
}

// relationPrompts is every relation call the model was asked, in order.
func (f *movingLearningChat) relationPrompts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.prompts...)
}

// endings is how many of its calls a build ended.
func (f *movingLearningChat) endings() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ended
}

// A build that finds the wiki changed under it stops at once: its calls in
// flight are ended, what it answered is kept, and its row no longer says a
// build is in flight. The task that follows waits for the wiki to stand still
// — asking nothing while it is being written — and then goes on from what was
// answered, asking no call twice.
func TestWikiLearningGraphIsSetAsideWhenTheWikiChangesUnderIt(t *testing.T) {
	repo := newFakeLearningRepo(wideLearningWiki(40))
	clock := time.Date(2026, 12, 17, 21, 20, 0, 0, time.UTC)
	model := &movingLearningChat{repo: repo, written: clock.Add(time.Second)}
	enqueuer := &fakeLearningEnqueuer{}
	pending := &fakeLearningPending{}
	// One call at a time, so that the third is the one that finds the wiki moved.
	service := NewWikiLearningGraphService(repo, fakeLearningPages{},
		fakeLearningKB{config: &types.WikiConfig{IngestMapParallel: 1, IngestReduceParallel: 1}},
		fakeLearningKnowledge{}, fakeLearningModels{chat: model}, enqueuer, pending, nil).(*wikiLearningGraphService)
	service.now = func() time.Time { return clock }
	// The heartbeat is what finds the wiki moved.
	service.progressEvery = 2 * time.Millisecond
	ids := 0
	service.newID = func() string {
		ids++
		return fmt.Sprintf("relation-%d", ids)
	}
	ctx := context.Background()

	require.NoError(t, service.Handle(ctx, scheduledLearningBuild(t, 7, "kb-1")))
	// The forty pages are shown in three calls; two were answered before the
	// wiki moved, and the third was ended.
	require.Equal(t, 1, model.endings(), "the call in flight was not ended")
	kept, answered := repo.keptCalls()
	require.Equal(t, 2, kept, "what the build answered before the wiki moved was not kept")
	require.Equal(t, kept, answered)
	require.NotEqual(t, types.WikiLearningGraphBuilding, repo.row.Status, "the row still says a build is in flight")
	how, err := service.Status(ctx, "kb-1")
	require.NoError(t, err)
	require.Equal(t, "stale", how.State, "a build that is not running reads as in flight: %+v", how)
	// One task is left to take the build up, after a while, and to wait for the
	// wiki to stand still first.
	require.Len(t, enqueuer.tasks, 1)
	id := enqueuer.idOf(t, 0)
	require.True(t, strings.HasPrefix(id, types.TypeWikiLearningGraph+":recheck:kb-1:"), "set aside as %q", id)
	require.True(t, enqueuer.delayed(t, 0, wikiLearningRecheckDelay), "the build was taken up again at once")
	var asked WikiLearningGraphPayload
	require.NoError(t, json.Unmarshal(enqueuer.tasks[0].Payload(), &asked))
	require.True(t, asked.Waiting, "the task that follows was not told to wait: %+v", asked)

	// The wiki was written to a moment ago: the build is left waiting, and
	// nothing is asked.
	clock = clock.Add(wikiLearningRecheckDelay)
	require.NoError(t, service.Handle(ctx, enqueuer.waiting(t, 0)))
	require.Len(t, enqueuer.tasks, 2, "a build left waiting asked for nothing to take it up")
	require.Len(t, model.relationPrompts(), 3, "pages were read while the wiki was being written")
	require.NotEqual(t, types.WikiLearningGraphBuilding, repo.row.Status, "a waiting build took the row")

	// Once the wiki has stood still for a while, the build goes on from what
	// was answered: the two calls answered before are not asked again.
	clock = clock.Add(wikiLearningQuiet)
	require.NoError(t, service.Handle(ctx, enqueuer.waiting(t, 1)))
	kept, answered = repo.keptCalls()
	require.Equal(t, 3, kept)
	require.Equal(t, kept, answered)
	require.Equal(t, types.WikiLearningGraphReady, repo.row.Status)
	_, current, err := service.Graph(ctx, "kb-1")
	require.NoError(t, err)
	require.True(t, current)
	prompts := model.relationPrompts()
	require.Len(t, prompts, 4, "a call answered before the wiki moved was asked again")
	require.Equal(t, prompts[2], prompts[3], "the call that was ended was not the one taken up")
	require.Equal(t, 1, model.endings(), "a build on a wiki that stands still was ended")
	require.Len(t, enqueuer.tasks, 2, "a build that was finished handed on again")
}

// A document still on its way into a base's wiki is a wiki not written yet:
// a build asked of it meanwhile asks nothing and is looked at again later, and
// is had once the document is in. A build handed on, or asked for by a
// finalize pass, is not made to wait for a wiki that merely was written to.
func TestWikiLearningGraphWaitsForDocumentsOnTheirWayIntoTheWiki(t *testing.T) {
	repo := newFakeLearningRepo(learningWiki())
	model := &fakeLearningChat{}
	enqueuer := &fakeLearningEnqueuer{}
	pending := &fakeLearningPending{}
	service := newLearningService(repo, model, enqueuer, pending)
	service.models = fakeLearningModels{chat: model}
	ctx := context.Background()
	require.NoError(t, pending.Enqueue(ctx, &types.TaskPendingOp{
		TenantID: 7, TaskType: wikiTaskType, Scope: wikiTaskScope, ScopeID: "kb-1", Op: "ingest", DedupKey: "doc-2",
	}))
	require.NoError(t, service.Handle(ctx, scheduledLearningBuild(t, 7, "kb-1")))
	require.Zero(t, model.askedAbout(""), "pages were read while a document was on its way into the wiki")
	require.Len(t, enqueuer.tasks, 1, "a waiting build asked for nothing to look again")
	require.True(t, enqueuer.delayed(t, 0, wikiLearningRecheckDelay), "the build was taken up again at once")
	var asked WikiLearningGraphPayload
	require.NoError(t, json.Unmarshal(enqueuer.tasks[0].Payload(), &asked))
	require.False(t, asked.Waiting, "a build left waiting for a document was told to wait for the wiki's quiet")

	// The document is in: the build is had.
	pending.mu.Lock()
	pending.rows = nil
	pending.mu.Unlock()
	require.NoError(t, service.Handle(ctx, enqueuer.waiting(t, 0)))
	_, current, err := service.Graph(ctx, "kb-1")
	require.NoError(t, err)
	require.True(t, current)
	require.Len(t, enqueuer.tasks, 1, "a build that was finished handed on again")
}

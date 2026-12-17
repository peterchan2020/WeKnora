package service

// A page watching a build is told how many calls it has made while it makes
// them: a build that runs for hours does not sit at zero calls because its
// phase is not over.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// relationCall says whether a prompt is one a build asks about the relations
// between pages — and not the one that sorts the entities, which shows pages
// too.
func relationCall(prompt string) bool {
	return strings.Contains(prompt, `{"relations":[`)
}

// inFlightLearningChat is the model a build asks that, while a relation call
// is in flight, reads what the row of the graph says of the build so far.
type inFlightLearningChat struct {
	fakeLearningChat
	repo *fakeLearningRepo
	// said is what the row said while the relation call was in flight.
	said *types.WikiLearningGraphStats
}

func (f *inFlightLearningChat) Chat(ctx context.Context, messages []chat.Message, options *chat.ChatOptions,
) (*types.ChatResponse, error) {
	if prompt := messages[len(messages)-1].Content; relationCall(prompt) {
		// What the row says once the heartbeat has spoken of the relations: the
		// count is read while the call is still in flight, not after a sleep.
		deadline := time.Now().Add(5 * time.Second)
		for f.said == nil && time.Now().Before(deadline) {
			f.repo.mu.Lock()
			if stats := storedStats(f.repo.row); stats != nil && stats.Progress != nil &&
				stats.Progress.Phase == types.WikiLearningPhaseRelations {
				f.said = stats
			}
			f.repo.mu.Unlock()
			if f.said == nil {
				time.Sleep(time.Millisecond)
			}
		}
	}
	return f.fakeLearningChat.Chat(ctx, messages, options)
}

// A build in flight says how many calls it has made as it makes them, not once
// its phase is over: a page watching a long build sees the count move.
func TestWikiLearningGraphSaysItsCallsWhileItMakesThem(t *testing.T) {
	repo := newFakeLearningRepo(learningWiki())
	model := &inFlightLearningChat{repo: repo}
	service := newFollowingLearningService(repo, model, fakeLearningKB{}, &fakeLearningEnqueuer{})
	service.progressEvery = time.Millisecond
	require.NoError(t, service.Handle(context.Background(), scheduledLearningBuild(t, 7, "kb-1")))
	require.NotNil(t, model.said, "the row said nothing of the build while a relation call was in flight")
	// One call sorted the entities and four read a page before the relations
	// were asked about.
	require.GreaterOrEqual(t, model.said.Calls, 5, "a build that had made five calls said it made %+v", model.said)
	require.Equal(t, types.WikiLearningPhaseRelations, model.said.Progress.Phase)
}

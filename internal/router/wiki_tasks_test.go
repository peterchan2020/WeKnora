package router

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

type wikiTaskHandlerStub struct{}

func (wikiTaskHandlerStub) Handle(context.Context, *asynq.Task) error { return nil }

type wikiTaskLearningStub struct {
	interfaces.WikiLearningGraphService
}

func (wikiTaskLearningStub) Handle(context.Context, *asynq.Task) error { return nil }

// The wiki's ingest, its finalize pass and the learning graph the pass asks
// for are registered alike wherever tasks run — the asynq pools and the Lite
// executor share the one registration — so no executor is left without the
// build the others make.
func TestWikiTasksAreRegisteredAlike(t *testing.T) {
	registered := map[string]bool{}
	registerWikiHandlers(func(kind string, handler func(context.Context, *asynq.Task) error) {
		if registered[kind] {
			t.Errorf("%s is registered twice", kind)
		}
		if handler == nil {
			t.Errorf("%s is registered without a handler", kind)
		}
		registered[kind] = true
	}, wikiTaskParams{ingest: wikiTaskHandlerStub{}, learning: wikiTaskLearningStub{}})

	for _, kind := range []string{types.TypeWikiIngest, types.TypeWikiFinalize, types.TypeWikiLearningGraph} {
		if !registered[kind] {
			t.Errorf("%s is not registered", kind)
		}
	}
	if len(registered) != 3 {
		t.Errorf("registered %v, want the wiki's three tasks", registered)
	}
	// Each lands on the wiki queue, where the dedicated pool drains it.
	for kind := range registered {
		if queue, declared := types.QueueForTaskType(kind); !declared || queue != types.QueueWiki {
			t.Errorf("%s is declared for queue %q, want %s", kind, queue, types.QueueWiki)
		}
	}
}

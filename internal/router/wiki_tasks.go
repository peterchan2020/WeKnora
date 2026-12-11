package router

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

// wikiTaskParams is what the wiki's tasks run on.
type wikiTaskParams struct {
	ingest   interfaces.TaskHandler
	learning interfaces.WikiLearningGraphService
}

// registerWikiHandlers binds the wiki's tasks — its ingest batches, the
// finalize pass that follows them and the learning graph the pass asks for —
// to register, so that the asynq pools and the Lite executor run the same ones.
func registerWikiHandlers(register func(string, func(context.Context, *asynq.Task) error), params wikiTaskParams) {
	// The ingest batches and the debounced KB-global finalize both route to the
	// same dispatch (ingest switches on task type) and land on QueueWiki, so the
	// dedicated wiki pool serves them. The finalize pass asks for the learning
	// graph once the wiki has stopped changing; the build runs on the same pool,
	// its model calls being the wiki's own kind of work.
	register(types.TypeWikiIngest, params.ingest.Handle)
	register(types.TypeWikiFinalize, params.ingest.Handle)
	register(types.TypeWikiLearningGraph, params.learning.Handle)
}

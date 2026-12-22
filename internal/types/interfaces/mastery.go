package interfaces

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// ErrMasteryPathRevision is the fallback fence: the path changed under a unit
// of work that did not hold its row lock. Nothing of that work was kept.
var ErrMasteryPathRevision = errors.New("mastery path changed while it was being updated")

// What designing a route refuses, and the tutor's tool and the REST handler
// each report their own way: the first three are the learner's to put right,
// the last two the workspace's.
var (
	// ErrMasterySourcesRequired is a design asked with nothing bound to design
	// a route from.
	ErrMasterySourcesRequired = errors.New("no material is bound to design a mastery path from")
	// ErrMasterySourcesUnreadable is a design from uploads alone of which no
	// text could be read.
	ErrMasterySourcesUnreadable = errors.New("the uploaded material holds no text a route could be read from")
	// ErrMasterySourceNotFound is a knowledge base or document a path cannot be
	// built on. Another tenant's is reported the same way: whether it exists is
	// not the caller's to learn.
	ErrMasterySourceNotFound = errors.New("mastery path material is not found")
	// ErrMasteryNoOutlineModel is a workspace with no chat model to design a
	// route with.
	ErrMasteryNoOutlineModel = errors.New("no chat model is available to design a learning route")
	// ErrMasteryOutlineUnavailable is material no route could be designed for:
	// the model was asked, and never answered a valid one.
	ErrMasteryOutlineUnavailable = errors.New("no learning route could be designed from the material")
	// ErrMasteryNothingToContinue is a route asked to go on from one the
	// learner already has, with no page left after it to design from.
	ErrMasteryNothingToContinue = errors.New("nothing is left after the route to go on to")
)

// MasteryPathTx is one unit of work over a mastery path, and the engine's
// view of it: the path's aggregate and its question rows commit together or
// not at all.
type MasteryPathTx interface {
	// The question lifecycle runs on the engine's transaction.
	mastery.InteractionTx
	// Path is the path row as this unit of work sees it. A change to its
	// name, goal, status or materials is committed with everything else it
	// changed.
	Path() *types.MasteryPath
}

// MasteryPathRepository stores mastery paths, the chat sessions bound to them
// and the questions posed on them. Implementations are tenant-aware: every
// query carries the tenant, so a user only ever reaches their own paths.
type MasteryPathRepository interface {
	// CreatePath stores a new path under the id and revision it carries.
	CreatePath(ctx context.Context, path *types.MasteryPath) error
	// GetPath reads a path by id. It is gorm.ErrRecordNotFound when there is none.
	GetPath(ctx context.Context, tenantID uint64, pathID string) (*types.MasteryPath, error)
	// ListPaths reads a user's paths, newest first.
	ListPaths(ctx context.Context, tenantID uint64, userID string) ([]*types.MasteryPath, error)
	// Mutate runs fn over one path under its lock and commits what fn changed
	// with one revision bump. When fn returns an error nothing is kept. A
	// unit of work that ran without the lock (a writer that slipped past it)
	// fails with ErrMasteryPathRevision rather than overwriting.
	Mutate(ctx context.Context, tenantID uint64, pathID string, fn func(tx MasteryPathTx) error) error
	// LoadState reads the path's aggregate without taking a lock.
	LoadState(ctx context.Context, tenantID uint64, pathID string) (*mastery.LearningProgress, error)
	// BindSession binds a chat session to a path, replacing any binding it had.
	BindSession(ctx context.Context, binding *types.MasteryPathSession) error
	// GetSessionBinding reads a session's binding within the tenant: nil (not
	// an error) when the session is on no path there.
	GetSessionBinding(ctx context.Context, tenantID uint64, sessionID string,
	) (*types.MasteryPathSession, error)
	// UnbindSession detaches a session from its path, and reports whether it was bound.
	UnbindSession(ctx context.Context, tenantID uint64, sessionID string) (bool, error)
	// FindInteractions reads questions by id across one learner's paths, with
	// their documents. Ids are the tutor's own per path, so one id can come
	// back on more than one path; nothing is read for an empty id list.
	FindInteractions(ctx context.Context, tenantID uint64, userID string, ids []string,
	) ([]*mastery.Interaction, error)
}

// MasteryService is what the rest of WeKnora does with mastery paths: a
// learner's paths and the chat sessions bound to them, and the unit of work
// the tutor's tools and a chat turn run on a path. A path is its owner's:
// whoever else asks for it is told it does not exist.
type MasteryService interface {
	// CreatePath starts a path as a draft on one knowledge base: a goal, no
	// outline, no progress.
	CreatePath(ctx context.Context, tenantID uint64, userID, knowledgeBaseID, name, goal string,
	) (*types.MasteryPath, error)
	// DraftPath builds a path on a knowledge base around a goal and returns
	// the draft with its outline. The route is designed from what the base
	// holds, read in the language of the request. mustCover names documents a
	// previous route left out, for this one to give a region to.
	DraftPath(ctx context.Context, tenantID uint64, userID, knowledgeBaseID, name, goal string,
		mustCover []string,
	) (*types.MasteryPathDesign, error)
	// DesignPath designs a route from the materials a turn bound to the
	// conversation, for the session the turn is on, and returns the draft
	// with its outline. A session on no path gets a new draft and is bound to
	// it; one on a draft has its outline replaced by the revision; one on a
	// path already being studied gets a new draft beside it, which the session
	// moves to — the path studied keeps its progress. The route is designed
	// in the language of the request, and by the models the request names: the
	// tutoring agent's settings, else the workspace's utility model.
	DesignPath(ctx context.Context, tenantID uint64, userID, sessionID string,
		request types.MasteryDesignRequest,
	) (*types.MasteryPathDesign, error)
	// ConfirmPath makes the draft the session is bound to studiable. It is
	// ErrMasteryPathNotFound when the session is on no path of the user's.
	ConfirmPath(ctx context.Context, tenantID uint64, userID, sessionID string) (*types.MasteryPath, error)
	// DescribePath reads one of the user's paths with its outline.
	DescribePath(ctx context.Context, tenantID uint64, userID, pathID string) (*types.MasteryPathView, error)
	// DescribePaths reads the user's paths with their outlines, newest first.
	DescribePaths(ctx context.Context, tenantID uint64, userID string) ([]*types.MasteryPathView, error)
	// GetPath reads one of the user's paths.
	GetPath(ctx context.Context, tenantID uint64, userID, pathID string) (*types.MasteryPath, error)
	// ListPaths reads the user's paths, newest first.
	ListPaths(ctx context.Context, tenantID uint64, userID string) ([]*types.MasteryPath, error)
	// ActivatePath makes a path that has an outline studiable.
	ActivatePath(ctx context.Context, tenantID uint64, userID, pathID string) (*types.MasteryPath, error)
	// ArchivePath stops a path posing questions; its progress stays.
	ArchivePath(ctx context.Context, tenantID uint64, userID, pathID string) (*types.MasteryPath, error)
	// StartSession opens a chat session on an active path, the tutor and the
	// path's material selected, and binds it to the path.
	StartSession(ctx context.Context, tenantID uint64, userID, pathID string) (*types.Session, error)
	// SessionPath is the path a chat session of the tenant is bound to: nil
	// when it is on no path.
	SessionPath(ctx context.Context, tenantID uint64, sessionID string) (*types.MasteryPathSession, error)
	// SessionSources is what a turn on the path's session is scoped to when
	// the request names no source of its own: the path's knowledge bases and
	// documents. bound is false when the session is on no path, or the path
	// is gone; true for a route designed from uploads alone, whose scope is
	// empty.
	SessionSources(ctx context.Context, tenantID uint64, sessionID string,
	) (scope types.MasteryScope, bound bool, err error)
	// UnbindSession detaches a chat session from its path, and reports whether
	// it was bound.
	UnbindSession(ctx context.Context, tenantID uint64, sessionID string) (bool, error)
	// Mutate runs one unit of work over a path; see MasteryPathRepository.
	Mutate(ctx context.Context, tenantID uint64, pathID string, fn func(tx MasteryPathTx) error) error
	// LoadState reads a path's aggregate without taking a lock.
	LoadState(ctx context.Context, tenantID uint64, pathID string) (*mastery.LearningProgress, error)
	// Status is mastery_status: the path's map, the objective to work on now
	// and the question the learner has open — the working brief when asked
	// for.
	Status(ctx context.Context, tenantID uint64, pathID string, options mastery.StatusOptions,
	) (*mastery.ToolOutcome, error)
	// Pose is mastery_quiz: one question and its answer key are registered
	// with the server, and the question is put in front of the learner on
	// its card. What the call cannot register is a failed outcome, never an
	// error.
	Pose(ctx context.Context, tenantID uint64, pathID string, args mastery.ToolArgs,
	) (*mastery.ToolOutcome, error)
	// Grade is mastery_grade: the learner's answer to the open question — or
	// the one the call names — is ruled on, exactly where the stored key
	// settles it and by the judge otherwise. models is how the judge reaches a
	// model and is asked of it: the tutoring agent's settings, else the
	// workspace's utility model.
	Grade(ctx context.Context, tenantID uint64, pathID string, args mastery.ToolArgs,
		models types.MasteryModels,
	) (*mastery.ToolOutcome, error)
	// Assess is mastery_assess: the learner's explanation of a concept-type
	// objective goes to the judge, and a final verdict is recorded on its
	// gate. models is as for Grade.
	Assess(ctx context.Context, tenantID uint64, pathID string, args mastery.ToolArgs,
		models types.MasteryModels,
	) (*mastery.ToolOutcome, error)
	// Repair is mastery_repair_question: an invalid question is voided — out
	// of mastery, the error records and review — or its answer key is corrected
	// and the stored reply judged again, so only a final verdict is saved.
	// models is as for Grade.
	Repair(ctx context.Context, tenantID uint64, pathID string, args mastery.ToolArgs,
		models types.MasteryModels,
	) (*mastery.ToolOutcome, error)
	// Skip is mastery_skip_question: the open question is abandoned without an
	// attempt or mastery credit.
	Skip(ctx context.Context, tenantID uint64, pathID string) (*mastery.ToolOutcome, error)
	// Defer is mastery_defer_objective: an objective is left for later,
	// without being marked mastered.
	Defer(ctx context.Context, tenantID uint64, pathID string, args mastery.ToolArgs,
	) (*mastery.ToolOutcome, error)
	// OpenTurn is what a turn on a mastery path opens with: the status as the
	// turn reads it, the engine's rulings on the card the learner answered or
	// declined, and what the learner asked of a route's card — started, or
	// designed again — all made before the tutor is asked anything. nil when
	// the session is on no path of the tenant and asked nothing of a route.
	// models is how the turn's side calls reach their models, as for Grade.
	OpenTurn(ctx context.Context, tenantID uint64, sessionID, turnID string,
		answer *types.MasteryCardAnswer, skip *types.MasteryCardSkip, models types.MasteryModels,
		action *types.MasteryPathAction,
	) (*types.MasteryTurnOpening, error)
	// CloseTurn is what a turn on a mastery path closes with. A turn that
	// leaves the route whole — every objective mastered — where it opened on
	// one that was not, or the other way round, is the turn the learner
	// finished the route or reopened it: the path's status is read as the
	// turn leaves it and returned as the status tool's result, to keep with
	// the turn and publish like the opening's rulings, so the route's card
	// says so at once and again after a reload. nil when the route stands as
	// it did, when the session is on no path, and for a route still a draft.
	// openedWhole is whether the route was whole as the turn opened.
	CloseTurn(ctx context.Context, tenantID uint64, sessionID, turnID string, openedWhole bool,
	) (*types.AgentStep, error)
	// RecordLessons keeps that the objectives a turn settled were taught —
	// the only record an objective that asks for nothing but teaching has
	// (see types.MasteryTurnOpening.TeachOnly). asked is the objective the
	// learner asked the turn to teach: reply is its lesson, and nothing is
	// asked of a model about it. The other objectives that ask for nothing
	// but teaching and are not taught yet are read from reply and learner —
	// the learner's own message — themselves. Nothing is kept for an
	// objective that is examined or already recorded.
	RecordLessons(ctx context.Context, tenantID uint64, reply, asked, learner, sessionID, turnID string,
		models types.MasteryModels) error
	// UnearnedAnswers is the final answers of the problems the session's route
	// was cut from that the learner has yet to produce themselves (see
	// types.MasteryAnswerReader). None on a session on no path.
	UnearnedAnswers(ctx context.Context, tenantID uint64, sessionID string) ([]string, error)
	// HoldTurnPath takes the turn's lease on the path its session is bound to,
	// for as long as the turn runs: a second conversation's turn on the same
	// path is refused with an error wrapping the service's ErrMasteryPathBusy
	// rather than let two tutors change one learner's progress at once. The
	// returned function releases the lease; it is nil, with no error, for a
	// session on no path. A turn that can change nothing on a path need not
	// ask.
	HoldTurnPath(ctx context.Context, tenantID uint64, sessionID, turnID string) (func(), error)
	// StoredQuestions is the questions of those ids as the learner's paths hold
	// them, by id, answer key included: what a later turn replays a posed
	// question from. An id that names questions on more than one path is left
	// out rather than guessed at.
	StoredQuestions(ctx context.Context, tenantID uint64, userID string, ids []string,
	) (map[string]*mastery.PendingQuestion, error)
	// Now is the clock the engine's timestamps come from.
	Now() float64
}

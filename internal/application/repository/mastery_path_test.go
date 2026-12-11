package repository

// The mastery path repository over its tables: what a unit of work commits,
// what a failed one leaves behind, and the fences that hold. SQLite always;
// PostgreSQL when WEKNORA_REPOSITORY_TEST_POSTGRES_DSN is set, which is also
// the only backend where a unit of work holds the row lock. The tables are
// made from the models here; the migrations themselves are covered in
// internal/database.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const masteryNow = 1_800_000_000.0

// masteryTenant owns every row the tests make.
const masteryTenant = 7

// masteryConfig is a fresh configuration per database: gorm keeps state on
// the one it is handed. A missing row is this repository's ordinary outcome,
// so its log is off.
func masteryConfig() *gorm.Config {
	return &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)}
}

var masteryTables = []any{&types.MasteryPath{}, &types.MasteryPathSession{}, &types.MasteryInteraction{}}

func masteryBackends(t *testing.T, fn func(t *testing.T, db *gorm.DB)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) {
		// A file, not memory: a unit of work is a real transaction here.
		db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "mastery.db")+
			"?_busy_timeout=5000&_journal_mode=WAL"), masteryConfig())
		require.NoError(t, err)
		masteryClose(t, db)
		require.NoError(t, db.AutoMigrate(masteryTables...))
		fn(t, db)
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN to run against PostgreSQL")
		}
		db, err := gorm.Open(postgres.Open(dsn), masteryConfig())
		require.NoError(t, err)
		masteryClose(t, db)
		require.NoError(t, db.AutoMigrate(masteryTables...))
		// One database serves every test: start from no row of this tenant's.
		for _, table := range []any{&types.MasteryInteraction{}, &types.MasteryPathSession{}, &types.MasteryPath{}} {
			require.NoError(t, db.Where("tenant_id = ?", masteryTenant).Delete(table).Error)
		}
		fn(t, db)
	})
}

func masteryClose(t *testing.T, db *gorm.DB) {
	t.Helper()
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
}

// masteryRepository is the repository on the test's fixed clock.
func masteryRepository(db *gorm.DB) interfaces.MasteryPathRepository {
	repo := NewMasteryPathRepository(db).(*masteryPathRepository)
	repo.clock = func() float64 { return masteryNow }
	return repo
}

// masteryProgress is a path with one objective a memory question can test.
func masteryProgress(pathID string) *mastery.LearningProgress {
	progress := mastery.NewLearningProgress(pathID, masteryNow)
	progress.Modules = []*mastery.LearningModule{{
		ID: "m1", Name: "Foundations", PassThreshold: 0.7,
		KnowledgePoints: []*mastery.KnowledgePoint{{
			ID: "kp_mem", Name: "Facts", Type: mastery.KnowledgeMemory, ModuleID: "m1",
			PrerequisiteIDs: []string{}, TopicSourceIDs: []string{}, RequiredVisualTasks: []string{},
		}},
	}}
	progress.KnowledgeTypes["kp_mem"] = mastery.KnowledgeMemory
	return progress
}

func masteryPath(t *testing.T, id string) *types.MasteryPath {
	t.Helper()
	state, err := json.Marshal(masteryProgress(id))
	require.NoError(t, err)
	return &types.MasteryPath{
		ID: id, TenantID: 7, UserID: "learner", KnowledgeBaseID: "kb-1",
		Name: "Linear algebra", Goal: "Diagonalise a matrix", Status: types.MasteryPathActive,
		State: string(state),
	}
}

func masterySumQuestion() *mastery.PendingQuestion {
	return &mastery.PendingQuestion{
		QuestionID: "q-sum", KnowledgePointID: "kp_mem", ModuleID: "m1",
		Prompt: "What is 2 + 2?", QuestionType: "short", ExpectedAnswer: "4",
		Options: []*mastery.PendingOption{}, Explanation: "Two and two make four.",
	}
}

func masteryInteractionRow(t *testing.T, db *gorm.DB, pathID, interactionID string,
) types.MasteryInteraction {
	t.Helper()
	var row types.MasteryInteraction
	require.NoError(t, db.Where("path_id = ? AND interaction_id = ?", pathID, interactionID).
		First(&row).Error)
	return row
}

func masteryStoredProgress(t *testing.T, repo interfaces.MasteryPathRepository, pathID string,
) *mastery.LearningProgress {
	t.Helper()
	progress, err := repo.LoadState(context.Background(), 7, pathID)
	require.NoError(t, err)
	return progress
}

func mustMasteryJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	require.NoError(t, err)
	return data
}

// A question's id is its own per path, so reading by id names the learner:
// their paths are searched on the (path, question) key, and no question of
// anyone else's comes back.
func TestMasteryPathRepositoryFindsQuestionsAcrossALearnersPaths(t *testing.T) {
	masteryBackends(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		repo := masteryRepository(db)
		for _, spec := range []struct{ id, user string }{
			{"path-1", "learner"}, {"path-2", "learner"}, {"path-3", "someone-else"},
			{"path-4", "learner"},
		} {
			path := masteryPath(t, spec.id)
			path.UserID = spec.user
			require.NoError(t, repo.CreatePath(ctx, path))
		}
		// Each path poses one question — one is all a path holds open. The
		// learner's paths and someone else's do not see each other's questions.
		register := func(pathID, questionID, prompt string) {
			question := masterySumQuestion()
			question.QuestionID, question.Prompt = questionID, prompt
			require.NoError(t, repo.Mutate(ctx, 7, pathID, func(tx interfaces.MasteryPathTx) error {
				_, _, err := mastery.RegisterQuestion(tx, question,
					mastery.RegisterParams{SessionID: "s1", TurnID: "t1"})
				return err
			}))
		}
		register("path-1", "q-sum", "What is 2 + 2?")
		register("path-2", "q-mul", "What is 2 × 2?")
		register("path-3", "q-theirs", "Whose is this?")
		register("path-4", "q-again", "And again?")

		got, err := repo.FindInteractions(ctx, 7, "learner", []string{"q-sum", "q-mul", "q-theirs", "q-missing"})
		require.NoError(t, err)
		require.Len(t, got, 2)
		prompts := map[string]string{}
		for _, interaction := range got {
			prompts[interaction.InteractionID] = interaction.Question.Prompt
			require.Equal(t, "4", interaction.Question.ExpectedAnswer, "the key comes back with the question")
		}
		require.Equal(t, map[string]string{"q-sum": "What is 2 + 2?", "q-mul": "What is 2 × 2?"}, prompts,
			"the learner's own, across their paths, and no one else's")

		// The same id on a second path of the learner's comes back twice.
		require.NoError(t, db.Model(&types.MasteryInteraction{}).
			Where("path_id = ? AND interaction_id = ?", "path-4", "q-again").
			Update("interaction_id", "q-sum").Error)
		got, err = repo.FindInteractions(ctx, 7, "learner", []string{"q-sum"})
		require.NoError(t, err)
		require.Len(t, got, 2, "which path meant it is the caller's to know")

		// Nothing asked, nothing read.
		got, err = repo.FindInteractions(ctx, 7, "learner", nil)
		require.NoError(t, err)
		require.Empty(t, got)
	})
}

func TestMasteryPathRepositoryCommitsOneUnitOfWork(t *testing.T) {
	masteryBackends(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		repo := masteryRepository(db)
		path := masteryPath(t, "path-1")
		path.Status = types.MasteryPathDraft
		require.NoError(t, repo.CreatePath(ctx, path))

		// A unit of work commits the question row and the aggregate together,
		// under one revision. What it changed on the path row goes with them.
		err := repo.Mutate(ctx, 7, "path-1", func(tx interfaces.MasteryPathTx) error {
			_, created, err := mastery.RegisterQuestion(tx, masterySumQuestion(),
				mastery.RegisterParams{SessionID: "s1", TurnID: "t1"})
			require.NoError(t, err)
			require.True(t, created)
			tx.Path().Status = types.MasteryPathActive
			return nil
		})
		require.NoError(t, err)

		stored, err := repo.GetPath(ctx, 7, "path-1")
		require.NoError(t, err)
		require.EqualValues(t, 1, stored.Revision, "one unit of work, one revision")
		require.Equal(t, types.MasteryPathActive, stored.Status)
		require.Equal(t, clockTime(masteryNow).Unix(), stored.UpdatedAt.Unix())
		progress := masteryStoredProgress(t, repo, "path-1")
		require.Equal(t, "q-sum", progress.PendingQuestion.QuestionID)
		require.Equal(t, 1, progress.Version)
		row := masteryInteractionRow(t, db, "path-1", "q-sum")
		require.Equal(t, "registered", row.Status)
		require.Equal(t, "s1", row.SessionID)
		require.EqualValues(t, 7, row.TenantID)
		// The answer key is stored, and only stored: it is what grading reads.
		require.Contains(t, row.Doc, `"expected_answer":"4"`)

		// A unit of work that only reads changes nothing.
		require.NoError(t, repo.Mutate(ctx, 7, "path-1", func(tx interfaces.MasteryPathTx) error {
			require.NotNil(t, tx.ActiveInteraction())
			return nil
		}))
		unchanged, err := repo.GetPath(ctx, 7, "path-1")
		require.NoError(t, err)
		require.Equal(t, stored.Revision, unchanged.Revision)
		require.Equal(t, stored.UpdatedAt, unchanged.UpdatedAt)

		// A unit of work that fails keeps nothing, not even what it wrote
		// before failing.
		err = repo.Mutate(ctx, 7, "path-1", func(tx interfaces.MasteryPathTx) error {
			if _, err := mastery.MarkQuestionAwaiting(tx, "", "s1", "t2"); err != nil {
				return err
			}
			return errors.New("the turn was cancelled")
		})
		require.EqualError(t, err, "the turn was cancelled")
		require.Equal(t, "registered", masteryInteractionRow(t, db, "path-1", "q-sum").Status)
		after, err := repo.GetPath(ctx, 7, "path-1")
		require.NoError(t, err)
		require.Equal(t, stored.Revision, after.Revision)
		require.Equal(t, stored.State, after.State)

		// A path is its tenant's.
		_, err = repo.GetPath(ctx, 8, "path-1")
		require.ErrorIs(t, err, gorm.ErrRecordNotFound)
		err = repo.Mutate(ctx, 8, "path-1", func(interfaces.MasteryPathTx) error {
			t.Fatal("another tenant reached the path")
			return nil
		})
		require.ErrorIs(t, err, gorm.ErrRecordNotFound)

		// A path whose document is not its own does not load.
		require.NoError(t, db.Model(&types.MasteryPath{}).Where("id = ?", "path-1").
			Update("state", string(mustMasteryJSON(t, masteryProgress("another-path")))).Error)
		_, err = repo.LoadState(ctx, 7, "path-1")
		require.ErrorIs(t, err, errMasteryState)
	})
}

// A path is listed only for the user who owns it, newest first.
func TestMasteryPathRepositoryListsPathsPerUser(t *testing.T) {
	masteryBackends(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		repo := masteryRepository(db)
		base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		for index, id := range []string{"path-a", "path-b", "path-c"} {
			path := masteryPath(t, id)
			path.CreatedAt = base.Add(time.Duration(index) * time.Hour)
			if id == "path-c" {
				path.UserID = "someone-else"
			}
			require.NoError(t, repo.CreatePath(ctx, path))
		}
		mine, err := repo.ListPaths(ctx, 7, "learner")
		require.NoError(t, err)
		require.Len(t, mine, 2)
		require.Equal(t, "path-b", mine[0].ID)
		require.Equal(t, "path-a", mine[1].ID)
		theirs, err := repo.ListPaths(ctx, 8, "learner")
		require.NoError(t, err)
		require.Empty(t, theirs)
	})
}

func TestMasteryPathRepositoryRevisionFence(t *testing.T) {
	masteryBackends(t, func(t *testing.T, db *gorm.DB) {
		path := masteryPath(t, "path-1")
		require.NoError(t, masteryRepository(db).CreatePath(context.Background(), path))

		// A commit that carries a revision the row no longer has — a unit of
		// work that ran without the row lock — fails, and keeps nothing.
		stale := &masteryTx{
			db: db, path: path, revision: path.Revision - 1, now: masteryNow, changed: true,
			progress: masteryProgress("path-1"),
		}
		require.ErrorIs(t, stale.commit(), interfaces.ErrMasteryPathRevision)
		after, err := masteryRepository(db).GetPath(context.Background(), 7, "path-1")
		require.NoError(t, err)
		require.Equal(t, path.Revision, after.Revision)
		require.Equal(t, path.State, after.State)
	})
}

// Two units of work overlap on one path. On PostgreSQL the second waits for
// the first's row and reads what it wrote. SQLite has no row lock: the second
// commits while the first is still open, and the first — which read before
// that — is refused, so nothing it assumed still holds is written.
func TestMasteryPathRepositoryOverlappingUnitsOfWork(t *testing.T) {
	masteryBackends(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		repo := masteryRepository(db)
		require.NoError(t, repo.CreatePath(ctx, masteryPath(t, "path-1")))
		postgres := db.Name() == "postgres"

		holding, release := make(chan struct{}), make(chan struct{})
		firstErr := make(chan error, 1)
		var first, second sync.WaitGroup
		first.Add(1)
		go func() {
			defer first.Done()
			firstErr <- repo.Mutate(ctx, 7, "path-1", func(tx interfaces.MasteryPathTx) error {
				close(holding)
				<-release
				_, _, err := mastery.RegisterQuestion(tx, masterySumQuestion(), mastery.RegisterParams{})
				return err
			})
		}()
		<-holding

		other := masterySumQuestion()
		other.QuestionID = "q-other"
		secondErr := make(chan error, 1)
		second.Add(1)
		go func() {
			defer second.Done()
			secondErr <- repo.Mutate(ctx, 7, "path-1", func(tx interfaces.MasteryPathTx) error {
				_, _, err := mastery.RegisterQuestion(tx, other, mastery.RegisterParams{})
				return err
			})
		}()

		if postgres {
			select {
			case err := <-secondErr:
				t.Fatalf("the second unit of work did not wait for the row: %v", err)
			case <-time.After(300 * time.Millisecond):
			}
			close(release)
			first.Wait()
			second.Wait()
			require.NoError(t, <-firstErr)
			// The question it found open was the first one's, so it posed
			// nothing of its own.
			require.NoError(t, <-secondErr)
			require.Equal(t, "q-sum", masteryStoredProgress(t, repo, "path-1").PendingQuestion.QuestionID)
			return
		}

		second.Wait()
		require.NoError(t, <-secondErr)
		close(release)
		first.Wait()
		require.Error(t, <-firstErr, "a unit of work that read before another committed must not write")
		require.Equal(t, "q-other", masteryStoredProgress(t, repo, "path-1").PendingQuestion.QuestionID)
		var count int64
		require.NoError(t, db.Model(&types.MasteryInteraction{}).Count(&count).Error)
		require.EqualValues(t, 1, count, "nothing of the refused unit of work was kept")
	})
}

func TestMasteryPathRepositoryInteractionFences(t *testing.T) {
	masteryBackends(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		repo := masteryRepository(db)
		require.NoError(t, repo.CreatePath(ctx, masteryPath(t, "path-1")))
		require.NoError(t, repo.CreatePath(ctx, masteryPath(t, "path-2")))

		require.NoError(t, repo.Mutate(ctx, 7, "path-1", func(tx interfaces.MasteryPathTx) error {
			if _, _, err := mastery.RegisterQuestion(tx, masterySumQuestion(),
				mastery.RegisterParams{SessionID: "s1"}); err != nil {
				return err
			}
			_, _, err := mastery.GradeInteraction(tx, mastery.GradeInteractionParams{
				Answer: "4", QuestionID: "q-sum", Scheduler: mastery.NewScheduler(),
			})
			return err
		}))
		require.Equal(t, "graded", masteryInteractionRow(t, db, "path-1", "q-sum").Status)

		// A graded question never reopens under its id.
		err := repo.Mutate(ctx, 7, "path-1", func(tx interfaces.MasteryPathTx) error {
			return tx.PutInteraction(mastery.NewInteraction("path-1", masterySumQuestion(), "s2", "t2", masteryNow))
		})
		var transition *mastery.TransitionError
		require.ErrorAs(t, err, &transition)
		require.EqualError(t, err, "Invalid mastery interaction transition: graded -> registered")

		// The tutor names questions as it likes, per path: another path may
		// use the same name for its own question, and one path never puts a
		// row on another.
		err = repo.Mutate(ctx, 7, "path-2", func(tx interfaces.MasteryPathTx) error {
			return tx.PutInteraction(mastery.NewInteraction("path-1", masterySumQuestion(), "s2", "t2", masteryNow))
		})
		require.EqualError(t, err, "interaction path_id does not match transaction path")
		require.NoError(t, repo.Mutate(ctx, 7, "path-2", func(tx interfaces.MasteryPathTx) error {
			_, created, err := mastery.RegisterQuestion(tx, masterySumQuestion(),
				mastery.RegisterParams{SessionID: "s2", TurnID: "t2"})
			require.True(t, created, "the name is free on this path")
			return err
		}))
		require.Equal(t, "registered", masteryInteractionRow(t, db, "path-2", "q-sum").Status)
		require.Equal(t, "graded", masteryInteractionRow(t, db, "path-1", "q-sum").Status)

		// A row whose document does not decode is an error, not a missing row.
		// (It is stored closed: where the migration's index exists, a path
		// holds one open question, and path-2 has its own.)
		require.NoError(t, db.Create(&types.MasteryInteraction{
			PathID: "path-2", InteractionID: "q-broken", TenantID: 7, Status: "graded",
			CreatedAt: clockTime(masteryNow), Doc: `{"question": null}`, UpdatedAt: clockTime(masteryNow),
		}).Error)
		err = repo.Mutate(ctx, 7, "path-2", func(tx interfaces.MasteryPathTx) error {
			require.Nil(t, tx.GetInteraction("q-broken"))
			return nil
		})
		require.ErrorIs(t, err, errMasteryState)
		require.NoError(t, repo.Mutate(ctx, 7, "path-1", func(tx interfaces.MasteryPathTx) error {
			require.Nil(t, tx.GetInteraction("q-broken"), "another path's question is not this path's")
			return nil
		}))
	})
}

// The question lifecycle end to end, on what the repository stores: pose,
// present, answer, grade, and the retry that returns the stored result.
func TestMasteryPathRepositoryQuestionLifecycle(t *testing.T) {
	masteryBackends(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		repo := masteryRepository(db)
		require.NoError(t, repo.CreatePath(ctx, masteryPath(t, "path-1")))

		unit := func(work func(tx interfaces.MasteryPathTx) error) error {
			return repo.Mutate(ctx, 7, "path-1", func(tx interfaces.MasteryPathTx) error {
				if tx.Path().ID != "path-1" || tx.Progress().BookID != "path-1" {
					t.Fatal("the unit of work is not on the path asked for")
				}
				return work(tx)
			})
		}
		var graded *mastery.Interaction
		require.NoError(t, unit(func(tx interfaces.MasteryPathTx) error {
			interaction, created, err := mastery.RegisterQuestion(tx, masterySumQuestion(),
				mastery.RegisterParams{SessionID: "s1", TurnID: "t1"})
			require.True(t, created)
			graded = interaction
			return err
		}))
		require.NoError(t, unit(func(tx interfaces.MasteryPathTx) error {
			_, err := mastery.MarkQuestionAwaiting(tx, "q-sum", "s1", "t1")
			return err
		}))
		require.Equal(t, "awaiting_input", masteryInteractionRow(t, db, "path-1", "q-sum").Status)
		require.NoError(t, unit(func(tx interfaces.MasteryPathTx) error {
			_, err := mastery.RecordQuestionAnswer(tx, "4", "q-sum", "s1", "t2")
			return err
		}))
		require.Equal(t, "answered", masteryInteractionRow(t, db, "path-1", "q-sum").Status)

		require.NoError(t, unit(func(tx interfaces.MasteryPathTx) error {
			interaction, replayed, err := mastery.GradeInteraction(tx, mastery.GradeInteractionParams{
				Answer: "4", QuestionID: "q-sum", Scheduler: mastery.NewScheduler(),
				SessionID: "s1", TurnID: "t2",
			})
			require.False(t, replayed)
			graded = interaction
			return err
		}))
		require.Equal(t, mastery.InteractionGraded, graded.Status)
		require.Contains(t, masteryInteractionRow(t, db, "path-1", "q-sum").Doc, `"is_correct":true`)
		require.Equal(t, "graded", masteryInteractionRow(t, db, "path-1", "q-sum").Status)

		// The timestamps are the engine's numbers, round-tripped exactly.
		require.NoError(t, unit(func(tx interfaces.MasteryPathTx) error {
			stored := tx.GetInteraction("q-sum")
			require.Equal(t, masteryNow, stored.CreatedAt)
			require.Equal(t, masteryNow, stored.UpdatedAt)
			require.Equal(t, "4", stored.UserAnswer)
			require.Nil(t, tx.ActiveInteraction(), "a graded question is no longer open")
			return nil
		}))
		progress := masteryStoredProgress(t, repo, "path-1")
		require.Nil(t, progress.PendingQuestion)
		require.Len(t, progress.QuizAttempts, 1)
		require.True(t, progress.QuizAttempts[0].IsCorrect)
		require.Equal(t, 4, progress.Version, "four changes, each its own revision")

		// Grading again returns what was stored, and appends no attempt.
		require.NoError(t, unit(func(tx interfaces.MasteryPathTx) error {
			interaction, replayed, err := mastery.GradeInteraction(tx, mastery.GradeInteractionParams{
				Answer: "5", QuestionID: "q-sum", Scheduler: mastery.NewScheduler(),
			})
			require.True(t, replayed)
			require.Equal(t, "4", interaction.UserAnswer)
			return err
		}))
		require.Len(t, masteryStoredProgress(t, repo, "path-1").QuizAttempts, 1)
	})
}

// A clarification request waits on the path row, apart from the aggregate: it
// is kept alone without moving the path, it is cancelled by whatever moves the
// path on, and — like any change — it must not land on a path that moved
// under it.
func TestMasteryPathRepositoryKeepsPendingExplanations(t *testing.T) {
	masteryBackends(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		repo := masteryRepository(db)
		require.NoError(t, repo.CreatePath(ctx, masteryPath(t, "path-1")))
		before, err := repo.GetPath(ctx, 7, "path-1")
		require.NoError(t, err)

		unit := func(work func(tx interfaces.MasteryPathTx) error) error {
			return repo.Mutate(ctx, 7, "path-1", work)
		}
		stored := func() *types.MasteryPath {
			t.Helper()
			row, err := repo.GetPath(ctx, 7, "path-1")
			require.NoError(t, err)
			return row
		}
		waiting := func(sessionID, turnID, expected string) {
			t.Helper()
			require.NoError(t, unit(func(tx interfaces.MasteryPathTx) error {
				require.Equal(t, expected, mastery.PendingExplanation(tx, "kp_mem", sessionID, turnID))
				return nil
			}))
		}

		// An explanation kept alone is committed, and moves nothing else: no
		// revision, the aggregate and its timestamp as they were.
		require.NoError(t, unit(func(tx interfaces.MasteryPathTx) error {
			mastery.RecordPendingExplanation(tx, "kp_mem", "a thing you remember", "", "s1", "t1")
			return nil
		}))
		after := stored()
		require.Equal(t, before.Revision, after.Revision, "a clarification kept alone bumps no revision")
		require.Equal(t, before.State, after.State)
		require.Equal(t, before.UpdatedAt, after.UpdatedAt)
		var kept []*mastery.PendingClarification
		require.NoError(t, json.Unmarshal([]byte(after.PendingExplanations), &kept))
		require.Equal(t, []*mastery.PendingClarification{{
			KnowledgePointID: "kp_mem", Explanation: "a thing you remember",
			SessionID: "s1", TurnID: "t1", CreatedAt: masteryNow,
		}}, kept)
		waiting("s1", "t2", "a thing you remember")

		// A unit of work that fails keeps no explanation either.
		err = unit(func(tx interfaces.MasteryPathTx) error {
			mastery.RecordPendingExplanation(tx, "kp_mem", "lost with the turn", "", "s1", "t3")
			return errors.New("the turn was cancelled")
		})
		require.EqualError(t, err, "the turn was cancelled")
		require.Equal(t, after.PendingExplanations, stored().PendingExplanations)

		// An event that moves the path on cancels what was waiting, and the
		// record of it stays: the request is on record, marked cancelled.
		require.NoError(t, unit(func(tx interfaces.MasteryPathTx) error {
			tx.Emit("mastery.assessed", map[string]any{"knowledge_point_id": "kp_mem"}, "s1", "t4")
			return nil
		}))
		after = stored()
		require.EqualValues(t, before.Revision+1, after.Revision)
		require.NoError(t, json.Unmarshal([]byte(after.PendingExplanations), &kept))
		require.Equal(t, []*mastery.PendingClarification{{
			KnowledgePointID: "kp_mem", Explanation: "a thing you remember",
			SessionID: "s1", TurnID: "t1", CreatedAt: masteryNow, Cancelled: true,
		}}, kept)
		waiting("s1", "t5", "")

		// An event that leaves the path where it was does not.
		require.NoError(t, unit(func(tx interfaces.MasteryPathTx) error {
			mastery.RecordPendingExplanation(tx, "kp_mem", "still waiting", "", "s2", "t1")
			tx.Emit("attempt.recorded", map[string]any{"knowledge_point_id": "kp_mem"}, "s2", "t1")
			return nil
		}))
		waiting("s2", "t2", "still waiting")
		// The cancelled request stays cancelled.
		waiting("s1", "t6", "")

		// A request waits for a day, no longer.
		later := NewMasteryPathRepository(db).(*masteryPathRepository)
		later.clock = func() float64 { return masteryNow + mastery.PendingExplanationTTL + 1 }
		require.NoError(t, later.Mutate(ctx, 7, "path-1", func(tx interfaces.MasteryPathTx) error {
			require.Equal(t, "", mastery.PendingExplanation(tx, "kp_mem", "s2", "t3"))
			return nil
		}))
		after = stored()

		// A clarification kept alone is fenced like any change: it must not
		// land on a path that moved under it.
		stale := &masteryTx{
			db: db, path: after, revision: after.Revision - 1, now: masteryNow, pendingSet: true,
			pending: []*mastery.PendingClarification{{
				KnowledgePointID: "kp_mem", Explanation: "late", SessionID: "s3",
				TurnID: "t1", CreatedAt: masteryNow,
			}},
		}
		require.ErrorIs(t, stale.commit(), interfaces.ErrMasteryPathRevision)
		require.Equal(t, after.PendingExplanations, stored().PendingExplanations)

		// A path whose list does not decode does not load.
		require.NoError(t, db.Model(&types.MasteryPath{}).Where("id = ?", "path-1").
			Update("pending_explanations", "{not json").Error)
		err = repo.Mutate(ctx, 7, "path-1", func(interfaces.MasteryPathTx) error { return nil })
		require.ErrorIs(t, err, errMasteryState)
	})
}

func TestMasteryPathRepositorySessionBindings(t *testing.T) {
	masteryBackends(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		repo := masteryRepository(db)
		require.NoError(t, repo.CreatePath(ctx, masteryPath(t, "path-1")))
		require.NoError(t, repo.CreatePath(ctx, masteryPath(t, "path-2")))

		binding, err := repo.GetSessionBinding(ctx, 7, "s1")
		require.NoError(t, err)
		require.Nil(t, binding, "a session that was never bound is not an error")

		require.NoError(t, repo.BindSession(ctx, &types.MasteryPathSession{
			SessionID: "s1", TenantID: 7, UserID: "learner", PathID: "path-1",
		}))
		binding, err = repo.GetSessionBinding(ctx, 7, "s1")
		require.NoError(t, err)
		require.NotNil(t, binding)
		require.Equal(t, "path-1", binding.PathID)
		require.Equal(t, types.MasteryPathSessionModeStudy, binding.Mode)
		// Another tenant does not see the binding.
		binding, err = repo.GetSessionBinding(ctx, 8, "s1")
		require.NoError(t, err)
		require.Nil(t, binding)

		// Binding the session again moves it: a session is on one path.
		require.NoError(t, repo.BindSession(ctx, &types.MasteryPathSession{
			SessionID: "s1", TenantID: 7, UserID: "learner", PathID: "path-2",
		}))
		binding, err = repo.GetSessionBinding(ctx, 7, "s1")
		require.NoError(t, err)
		require.Equal(t, "path-2", binding.PathID)
		var count int64
		require.NoError(t, db.Model(&types.MasteryPathSession{}).Where("session_id = ?", "s1").Count(&count).Error)
		require.EqualValues(t, 1, count)

		// Only its tenant detaches it.
		detached, err := repo.UnbindSession(ctx, 8, "s1")
		require.NoError(t, err)
		require.False(t, detached)
		detached, err = repo.UnbindSession(ctx, 7, "s1")
		require.NoError(t, err)
		require.True(t, detached)
		detached, err = repo.UnbindSession(ctx, 7, "s1")
		require.NoError(t, err)
		require.False(t, detached)
		binding, err = repo.GetSessionBinding(ctx, 7, "s1")
		require.NoError(t, err)
		require.Nil(t, binding)
	})
}

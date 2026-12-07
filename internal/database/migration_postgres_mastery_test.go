package database

import (
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/stretchr/testify/require"
)

// TestPostgresMasteryMigration brings the disposable database
// (TestPostgresMigrationsServeAgentHistory describes one) to the mastery
// migration the way the server does, backs that migration out through the
// migrator, and applies it again: the three tables and their indexes go and
// come back, and the index that lets a path hold one open question holds on a
// real PostgreSQL. The database ends at the latest version with a few rows in
// mastery_interactions, which its next down migration drops with the table.
// SQLite twin: TestSQLiteMasteryMigrationRollsBack.
func TestPostgresMasteryMigration(t *testing.T) {
	dsn := os.Getenv("WEKNORA_MIGRATION_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_MIGRATION_TEST_POSTGRES_DSN to run PostgreSQL migration tests")
	}
	root := sqliteRepoRoot(t)
	chdirAndRestore(t, root)
	require.NoError(t, RunMigrationsWithOptions(dsn, MigrationOptions{}))

	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	m, err := migrate.New("file://migrations/versioned", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = m.Close() })

	assertSchema := func(up bool) {
		t.Helper()
		for _, table := range []string{"mastery_paths", "mastery_path_sessions", "mastery_interactions"} {
			var found int
			require.NoError(t, db.QueryRow(
				"SELECT count(*) FROM pg_tables WHERE tablename = $1", table).Scan(&found))
			require.Equalf(t, up, found == 1, "table %s", table)
		}
		for _, index := range []string{
			"idx_mastery_paths_owner", "idx_mastery_path_sessions_path",
			"idx_mastery_interactions_path", "idx_mastery_interactions_open",
		} {
			var found int
			require.NoError(t, db.QueryRow(
				"SELECT count(*) FROM pg_indexes WHERE indexname = $1", index).Scan(&found))
			require.Equalf(t, up, found == 1, "index %s", index)
		}
		var described int
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM information_schema.columns
			WHERE table_name = 'mastery_paths' AND column_name = 'description'`).Scan(&described))
		require.Equalf(t, up, described == 1, "column mastery_paths.description")
	}
	stamp := time.Unix(1_800_000_000, 0).UTC()
	pose := func(pathID, interactionID, status string) error {
		_, err := db.Exec(`INSERT INTO mastery_interactions
			(path_id, interaction_id, tenant_id, status, created_at, doc, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			pathID, interactionID, 7, status, stamp, "{}", stamp)
		return err
	}
	// A refused statement would leave the connection's transaction aborted,
	// so it gets a savepoint to fail in.
	refused := func(pathID, interactionID, status string) {
		t.Helper()
		tx, err := db.Begin()
		require.NoError(t, err)
		t.Cleanup(func() { _ = tx.Rollback() })
		_, err = tx.Exec(`SAVEPOINT open_question`)
		require.NoError(t, err)
		_, err = tx.Exec(`INSERT INTO mastery_interactions
			(path_id, interaction_id, tenant_id, status, created_at, doc, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			pathID, interactionID, 7, status, stamp, "{}", stamp)
		require.Errorf(t, err, "a second open question (%s) must be refused", status)
		require.NoError(t, tx.Rollback())
	}

	assertSchema(true)

	// Target the mastery migration even when newer migrations exist.
	const masteryVersion = 143
	require.NoError(t, ignoreNoChange(m.Migrate(masteryVersion-1)))
	assertSchema(false)

	require.NoError(t, ignoreNoChange(m.Migrate(masteryVersion)))
	assertSchema(true)
	// One open question per path; each path names its own questions.
	require.NoError(t, pose("path-1", "q1", "awaiting_input"))
	require.NoError(t, pose("path-2", "q1", "registered"))
	for _, status := range []string{"registered", "awaiting_input", "answered"} {
		refused("path-1", "q2", status)
	}
	require.NoError(t, pose("path-1", "q3", "graded"))
	require.NoError(t, pose("path-1", "q4", "abandoned"))

	// A path carries its route's summary beside its goal.
	_, err = db.Exec(`INSERT INTO mastery_paths
		(id, tenant_id, user_id, knowledge_base_id, name, goal, description, status, state)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		"path-9", 7, "learner", "kb-1", "Vectors", "Diagonalise", "From vectors to eigenvalues.", "draft", "{}")
	require.NoError(t, err)
	var description string
	require.NoError(t, db.QueryRow(
		`SELECT description FROM mastery_paths WHERE id = $1`, "path-9").Scan(&description))
	require.Equal(t, "From vectors to eigenvalues.", description)
}

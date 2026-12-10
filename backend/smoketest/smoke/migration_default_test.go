package smoke

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// highestMigration returns the highest NNN prefix of the NNN_*.sql files in dir.
func highestMigration(t *testing.T, dir string) int {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "[0-9][0-9][0-9]_*.sql"))
	if err != nil {
		t.Fatalf("glob %s: %v", dir, err)
	}
	if len(files) == 0 {
		t.Fatalf("no NNN_*.sql migrations in %s", dir)
	}
	max := 0
	for _, f := range files {
		n, err := strconv.Atoi(filepath.Base(f)[:3])
		if err != nil {
			t.Fatalf("migration %s: %v", f, err)
		}
		if n > max {
			max = n
		}
	}
	return max
}

// TestDefaultExpectMigration_MatchesMigrationFiles keeps the smoketest's default
// in step with the migrations. The default stayed at 2 after 003 and 004 were
// added, and every post-deploy smoke failed with "schema is at version 4, want 2".
func TestDefaultExpectMigration_MatchesMigrationFiles(t *testing.T) {
	dirs := []string{
		"../../gameserver-dotnet/GameServer/Persistence/Migrations", // canonical
		"../../deploy/db/migrations/gamestate",                      // ops copies
	}
	for _, dir := range dirs {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("migrations directory %s: %v", dir, err)
		}
		if got := highestMigration(t, dir); got != DefaultExpectMigration {
			t.Errorf("highest migration in %s is %d, DefaultExpectMigration is %d: bump the constant in helpers.go", dir, got, DefaultExpectMigration)
		}
	}
}

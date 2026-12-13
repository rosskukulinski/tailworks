package mgmt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestCheckSchemaMissingStore: CheckSchema on a SQLite path that doesn't
// exist reports that and creates nothing (#1063: tw backup on a joined
// host used to leave an empty mgmt.db in the backup by asking about it).
func TestCheckSchemaMissingStore(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mgmt.db")
	if _, err := CheckSchema(context.Background(), p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("CheckSchema on a missing store: %v, want a not-exist error", err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("CheckSchema created the store it was asked about")
	}
}

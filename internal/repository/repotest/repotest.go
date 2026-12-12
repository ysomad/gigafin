// Package repotest creates migrated SQLite databases for tests.
package repotest

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ysomad/gigafin/internal/repository"
)

func New(t testing.TB) *repository.Store {
	t.Helper()

	d, err := repository.Open(t.Context(), filepath.Join(t.TempDir(), "gigafin.db"), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, d.Close()) })
	return d
}

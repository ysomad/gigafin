package repository_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ysomad/gigafin/internal/repository"
)

func TestQueryLog(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		level slog.Level
		want  bool
	}{
		"debug": {slog.LevelDebug, true},
		"info":  {slog.LevelInfo, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: tc.level}))
			store, err := repository.Open(t.Context(), filepath.Join(t.TempDir(), "gigafin.db"), log)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, store.Close()) })
			buf.Reset() // the migrations

			_, err = store.Read().Settings.Get(t.Context(), 1)
			require.NoError(t, err)

			if !tc.want {
				assert.Empty(t, buf.String())
				return
			}
			var line struct {
				Level, Msg, Query, Conn string
				DurationMS              float64 `json:"duration_ms"`
			}
			require.NoError(t, json.Unmarshal(buf.Bytes(), &line), buf.String())
			assert.Equal(t, "DEBUG", line.Level)
			assert.Equal(t, "sql", line.Msg)
			assert.Equal(t, "GetUserSettings", line.Query)
			assert.Equal(t, "read", line.Conn)
		})
	}
}

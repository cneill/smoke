package fs_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	smokefs "github.com/cneill/smoke/pkg/fs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAtomicWrite(t *testing.T) {
	t.Parallel()

	// Testing successful overwrites of existing files
	t.Run("overwrite", func(t *testing.T) {
		t.Parallel()
		tempDir := t.TempDir()
		tempFile := filepath.Join(tempDir, "test.txt")

		require.NoError(t, os.WriteFile(tempFile, []byte("hello"), 0o644), "failed to write initial file contents")
		require.NoError(t, smokefs.AtomicWrite(tempFile, []byte("goodbye"), 0o640), "failed to update file contents")

		stat, err := os.Stat(tempFile)
		require.NoError(t, err, "failed to stat file")
		assert.Equal(t, fs.FileMode(0o640), stat.Mode().Perm())

		contents, err := os.ReadFile(tempFile)
		require.NoError(t, err, "failed to read file")
		assert.Equal(t, []byte("goodbye"), contents)
	})

	// Testing failed write to a non-absolute path
	t.Run("relative path", func(t *testing.T) {
		t.Parallel()
		require.ErrorContains(t, smokefs.AtomicWrite("rel/path", []byte("fail"), 0o644), "absolute path")
	})

	// Testing failed write to existing directory path
	t.Run("invalid dir path", func(t *testing.T) {
		t.Parallel()

		tempDir := t.TempDir()

		err := smokefs.AtomicWrite(tempDir, []byte("fail"), 0o644)
		require.ErrorContains(t, err, "failed to move")
		require.ErrorContains(t, err, "file exists")

		entries, err := os.ReadDir(tempDir)
		require.NoError(t, err, "failed to list files in temporary directory")

		assert.Empty(t, entries)
	})
}

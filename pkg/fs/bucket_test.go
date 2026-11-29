package fs_test

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"testing"

	"github.com/cneill/smoke/pkg/fs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCleanName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "simple_lowercase", input: "smoke", want: "smoke"},
		{name: "mixed_case_and_symbols", input: "My Project!", want: "my_project"},
		{name: "spaces_and_dashes", input: "feature/foo-bar 123", want: "feature_foo_bar_123"},
		{name: "trailing_underscores_trimmed", input: "abc___---", want: "abc"},
		{name: "empty", input: "", want: ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, fs.CleanName(test.input))
		})
	}
}

func TestProjectBucket(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	projectPath := filepath.Join(t.TempDir(), "My Project!")
	uncleanPath := projectPath + string(filepath.Separator) + "."

	expectedSum := sha256.Sum256([]byte(projectPath))
	expectedHash := hex.EncodeToString(expectedSum[:])[:12]
	expectedName := "my_project-" + expectedHash

	tests := []struct {
		name        string
		projectPath string
		wantSlug    string
		wantHash    string
		wantName    string
		wantErr     error
	}{
		{
			name:        "valid_absolute_path",
			projectPath: projectPath,
			wantSlug:    "my_project",
			wantHash:    expectedHash,
			wantName:    expectedName,
		},
		{
			name:        "cleans_project_path",
			projectPath: uncleanPath,
			wantSlug:    "my_project",
			wantHash:    expectedHash,
			wantName:    expectedName,
		},
		{
			name:        "rejects_relative_path",
			projectPath: "relative/project",
			wantErr:     fs.ErrNonAbsoluteProjectPath,
		},
		{
			name:        "rejects_empty_path",
			projectPath: "",
			wantErr:     fs.ErrNonAbsoluteProjectPath,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			bucket, err := fs.NewProjectBucket(baseDir, test.projectPath)
			if test.wantErr != nil {
				require.ErrorIs(t, err, test.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, projectPath, bucket.ProjectPath)
			assert.Equal(t, baseDir, bucket.BaseDir)
			assert.Equal(t, test.wantSlug, bucket.Slug())
			assert.Equal(t, test.wantHash, bucket.Hash())
			assert.Equal(t, test.wantName, bucket.Name())
			assert.Equal(t, filepath.Join(baseDir, test.wantName), bucket.Path())
			assert.Equal(t, filepath.Join(baseDir, test.wantName, "session.jsonl"), bucket.FilePath("session.jsonl"))
		})
	}
}

func TestNewSessionID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		sessionName string
		wantPattern string
	}{
		{
			name:        "simple_session",
			sessionName: "main",
			wantPattern: `^\d{8}T\d{6}-main-[0-9a-f]{8}$`,
		},
		{
			name:        "session_with_special_chars",
			sessionName: "My Feature!",
			wantPattern: `^\d{8}T\d{6}-my_feature-[0-9a-f]{8}$`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			id := fs.NewSessionID(test.sessionName)
			assert.Regexp(t, test.wantPattern, id)
		})
	}
}

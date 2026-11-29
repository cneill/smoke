package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/cneill/smoke/pkg/config"
	"github.com/cneill/smoke/pkg/fs"
	"github.com/cneill/smoke/pkg/plan"
	git "github.com/go-git/go-git/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func runSetupLogFile(t *testing.T, args []string, sessionID string) *os.File {
	t.Helper()

	var logFile *os.File

	cmd := &cli.Command{
		Name:  "smoke",
		Flags: flags(),
		Action: func(_ context.Context, cmd *cli.Command) error {
			var setupErr error

			logFile, setupErr = setupLogFile(cmd, sessionID)

			return setupErr
		},
	}

	require.NoError(t, cmd.Run(t.Context(), args))
	require.NotNil(t, logFile)

	return logFile
}

func TestSetupLogFile(t *testing.T) {
	repoDir := t.TempDir()
	_, err := git.PlainInit(repoDir, false)
	require.NoError(t, err)

	subDir := filepath.Join(repoDir, "nested", "pkg")
	require.NoError(t, os.MkdirAll(subDir, 0o755))

	nonGitDir := t.TempDir()

	tests := []struct {
		name        string
		args        []string
		sessionID   string
		sessionName string
		noGit       bool
		projectPath string
	}{
		{
			name:        "explicit_git_subdir_uses_repo_root_bucket",
			args:        []string{"smoke", "--provider", "ollama", "--session", "My Session!", subDir},
			sessionID:   "20261128T220000-my_session-deadbeef",
			sessionName: "my_session",
			noGit:       false,
			projectPath: subDir,
		},
		{
			name:        "non_git_project_with_no_git_flag",
			args:        []string{"smoke", "--provider", "ollama", "--no-git", "--session", "main", nonGitDir},
			sessionID:   "",
			sessionName: "main",
			noGit:       true,
			projectPath: nonGitDir,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())

			cwd := t.TempDir()
			t.Chdir(cwd)

			logFile := runSetupLogFile(t, test.args, test.sessionID)
			slog.Info("test log line", "case", test.name)
			require.NoError(t, logFile.Close())

			resolvedProjectPath, err := fs.ResolveProjectPath(test.projectPath, test.noGit)
			require.NoError(t, err)

			planStore, err := plan.NewStore(resolvedProjectPath)
			require.NoError(t, err)

			logsDir, err := config.GetLogsDirPath()
			require.NoError(t, err)

			expectedBucketDir := filepath.Join(logsDir, planStore.Bucket.Name())
			assert.Equal(t, expectedBucketDir, filepath.Dir(logFile.Name()))

			if test.sessionID != "" {
				assert.Equal(t, test.sessionID+".jsonl", filepath.Base(logFile.Name()))
			} else {
				assert.Regexp(t, `^\d{8}T\d{6}-`+test.sessionName+`-[0-9a-f]{8}\.jsonl$`, filepath.Base(logFile.Name()))
			}

			content, err := os.ReadFile(logFile.Name())
			require.NoError(t, err)
			assert.Contains(t, string(content), `"msg":"test log line"`)

			cwdEntries, err := os.ReadDir(cwd)
			require.NoError(t, err)
			assert.Empty(t, cwdEntries)
		})
	}
}

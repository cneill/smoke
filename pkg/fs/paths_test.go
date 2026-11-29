package fs_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cneill/smoke/pkg/fs"
	git "github.com/go-git/go-git/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetRelative(t *testing.T) { //nolint:funlen
	t.Parallel()

	dummyProjectPath := "/a/b/c"

	tests := []struct {
		name           string
		projectPath    string
		targetPath     string
		expectedResult string
		expectedErr    error
	}{
		{
			name:        "empty_project_path",
			projectPath: "",
			targetPath:  dummyProjectPath,
			expectedErr: fs.ErrInsecureProjectPath,
		},
		{
			name:        "root_project_path",
			projectPath: "/",
			targetPath:  dummyProjectPath,
			expectedErr: fs.ErrInsecureProjectPath,
		},
		{
			name:        "relative_project_path",
			projectPath: "a/b/c",
			targetPath:  "/d/e/f",
			expectedErr: fs.ErrNonAbsoluteProjectPath,
		},
		{
			name:           "empty_target_path",
			projectPath:    dummyProjectPath,
			targetPath:     "",
			expectedResult: dummyProjectPath,
		},
		{
			name:           "dot_target_path",
			projectPath:    dummyProjectPath,
			targetPath:     ".",
			expectedResult: dummyProjectPath,
		},
		{
			name:        "double_dot_target_path",
			projectPath: dummyProjectPath,
			targetPath:  "..",
			expectedErr: fs.ErrInsecureTargetPath,
		},
		{
			name:        "triple_dot_target_path",
			projectPath: dummyProjectPath,
			targetPath:  "...",
			expectedErr: fs.ErrInsecureTargetPath,
		},
		{
			name:        "root_with_relative_lead",
			projectPath: dummyProjectPath,
			targetPath:  "/..0",
			expectedErr: fs.ErrInsecureTargetPath,
		},
		{
			name:        "root_with_relative_lead",
			projectPath: dummyProjectPath,
			targetPath:  "C:\\..0",
			expectedErr: fs.ErrInsecureTargetPath,
		},
		{
			name:        "relative_dir_access",
			projectPath: dummyProjectPath,
			targetPath:  "../../../../etc/passwd",
			expectedErr: fs.ErrInsecureTargetPath,
		},
		{
			name:        "relative_windows_dir_access",
			projectPath: dummyProjectPath,
			targetPath:  "..\\..\\..\\..\\etc\\passwd",
			expectedErr: fs.ErrInsecureTargetPath,
		},
		{
			name:        "extra_dots_relative_dir_access",
			projectPath: dummyProjectPath,
			targetPath:  "./..././etc/passwd",
			expectedErr: fs.ErrInsecureTargetPath,
		},
		{
			name:           "extra_leading_dots",
			projectPath:    dummyProjectPath,
			targetPath:     "./././d/e/f",
			expectedResult: "/a/b/c/d/e/f",
		},
		{
			name:           "extra_trailing_dots",
			projectPath:    dummyProjectPath,
			targetPath:     "/d/e/f/./././",
			expectedResult: "/a/b/c/d/e/f",
		},
		{
			name:           "absolute_target_path",
			projectPath:    dummyProjectPath,
			targetPath:     "/d/e/f",
			expectedResult: "/a/b/c/d/e/f",
		},
		{
			name:           "relative_target_path",
			projectPath:    dummyProjectPath,
			targetPath:     "d/e/f/",
			expectedResult: "/a/b/c/d/e/f",
		},
		{
			name:           "target_path_double_separator_absolute",
			projectPath:    dummyProjectPath,
			targetPath:     "//d//e//f",
			expectedResult: "/a/b/c/d/e/f",
		},
		{
			name:           "target_path_double_separator_relative",
			projectPath:    dummyProjectPath,
			targetPath:     "d//e//f",
			expectedResult: "/a/b/c/d/e/f",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			result, err := fs.GetRelativePath(test.projectPath, test.targetPath)
			if test.expectedErr != nil {
				if !errors.Is(err, test.expectedErr) {
					t.Fatalf("expecting error %v, got %v", test.expectedErr, err)
				}
			} else if test.expectedResult != result {
				t.Fatalf("expecting result %q, got %q", test.expectedResult, result)
			}
		})
	}
}

func FuzzGetRelative(f *testing.F) {
	f.Add("/", "/a/b/c")
	f.Add("", "../../d/e/f")
	f.Add("a/b/c", "../../../../d/e/f/../../../")
	f.Add("C:\\project_dir", "/absolute/path")
	f.Add("C:\\absolute_path\\lol", "\\absolute\\path")
	f.Fuzz(func(t *testing.T, projectPath, targetPath string) {
		out, err := fs.GetRelativePath(projectPath, targetPath)
		if err != nil && errors.Is(err, fs.ErrOutsideBounds) {
			t.Errorf("%q, %v", out, err)
		}

		if err == nil && (out == "" || out == ".") {
			t.Errorf("%q", out)
		}
	})
}

func TestResolveProjectPath(t *testing.T) {
	t.Parallel()

	repoDir := t.TempDir()
	_, err := git.PlainInit(repoDir, false)
	require.NoError(t, err)

	canonicalRepoDir, err := filepath.EvalSymlinks(repoDir)
	require.NoError(t, err)

	subDir := filepath.Join(repoDir, "pkg", "nested")
	require.NoError(t, os.MkdirAll(subDir, 0o755))

	canonicalSubDir, err := filepath.EvalSymlinks(subDir)
	require.NoError(t, err)

	symlinkDir := filepath.Join(t.TempDir(), "repo-link")
	require.NoError(t, os.Symlink(subDir, symlinkDir))

	nonGitDir := t.TempDir()
	canonicalNonGitDir, err := filepath.EvalSymlinks(nonGitDir)
	require.NoError(t, err)

	tests := []struct {
		name    string
		path    string
		noGit   bool
		want    string
		wantErr bool
	}{
		{name: "git_repo_root", path: repoDir, want: canonicalRepoDir},
		{name: "git_subdir_resolves_to_repo_root", path: subDir, want: canonicalRepoDir},
		{name: "symlink_to_git_subdir_resolves_to_repo_root", path: symlinkDir, want: canonicalRepoDir},
		{name: "symlink_with_no_git_resolves_symlink_only", path: symlinkDir, noGit: true, want: canonicalSubDir},
		{name: "non_git_dir_with_no_git", path: nonGitDir, noGit: true, want: canonicalNonGitDir},
		{name: "non_git_dir_without_no_git_errors", path: nonGitDir, wantErr: true},
		{name: "non_existent_path_errors", path: filepath.Join(t.TempDir(), "does-not-exist"), noGit: true, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got, err := fs.ResolveProjectPath(test.path, test.noGit)
			if test.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

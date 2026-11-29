package fs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	git "github.com/go-git/go-git/v5"
)

var (
	ErrNonAbsoluteProjectPath = errors.New("project path is not an absolute path")
	ErrInsecureProjectPath    = errors.New("project path is insecure")
	ErrInsecureTargetPath     = errors.New("target path is insecure")
	ErrOutsideBounds          = errors.New("final path is not inside project directory")
)

// ResolveProjectPath canonicalizes path by converting it to an absolute path, verifying it exists, resolving symlinks,
// and (unless noGit is true) walking up to the containing git repository's worktree root.
func ResolveProjectPath(path string, noGit bool) (string, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("invalid project path %q: %w", path, err)
	}

	if _, err := os.Stat(absPath); err != nil {
		return "", fmt.Errorf("failed to stat project path %q: %w", absPath, err)
	}

	// Resolve symlinks so the project path is canonical regardless of noGit, and so it can be compared against the
	// git worktree root (which go-git returns with symlinks resolved).
	absPath, err = filepath.EvalSymlinks(absPath)
	if err != nil {
		return "", fmt.Errorf("failed to resolve symlinks in project path %q: %w", path, err)
	}

	if !noGit {
		repo, err := git.PlainOpenWithOptions(absPath, &git.PlainOpenOptions{DetectDotGit: true})
		if err != nil {
			return "", fmt.Errorf("failed to find git repository in project path %q: %w", absPath, err)
		}

		wt, err := repo.Worktree()
		if err != nil {
			return "", fmt.Errorf("failed to open git repository worktree in project path %q: %w", absPath, err)
		}

		gitRoot := wt.Filesystem.Root()

		gitRootAbs, err := filepath.Abs(gitRoot)
		if err != nil {
			return "", fmt.Errorf("git repository root %q is invalid: %w", gitRoot, err)
		}

		absPath = gitRootAbs
	}

	return absPath, nil
}

// GetRelativePath ensures that 'targetPath' does not attempt to escape 'projectPath', and returns the combined path if
// it can be done safely.
func GetRelativePath(projectPath, targetPath string) (string, error) {
	if err := validateProjectPath(projectPath); err != nil {
		return "", err
	}

	if hasTraversal(targetPath) {
		return "", ErrInsecureTargetPath
	}

	cleaned := filepath.Clean(targetPath)
	fullPath := filepath.Join(projectPath, cleaned)

	rel, err := filepath.Rel(projectPath, fullPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", ErrOutsideBounds
	}

	return fullPath, nil
}

func validateProjectPath(projectPath string) error {
	if projectPath == "" || projectPath == "/" {
		return ErrInsecureProjectPath
	}

	if !filepath.IsAbs(projectPath) {
		return ErrNonAbsoluteProjectPath
	}

	return nil
}

func hasTraversal(targetPath string) bool {
	return strings.HasPrefix(targetPath, "..") ||
		strings.Contains(targetPath, "../") ||
		strings.Contains(targetPath, "..\\") ||
		strings.Contains(targetPath, "/..") ||
		strings.Contains(targetPath, "\\..")
}

package fs

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/cneill/smoke/pkg/utils"
)

// ProjectBucket is the directory where project-scoped files (such as plans or logs) belonging to a specific project
// repository path live under a base directory (such as CONFIG_DIR/logs or CONFIG_DIR/plans). Callers should have
// already run 'projectPath' through [fs.ResolveProjectPath].
type ProjectBucket struct {
	BaseDir     string
	ProjectPath string
}

func NewProjectBucket(baseDir, projectPath string) (ProjectBucket, error) {
	if !filepath.IsAbs(projectPath) {
		return ProjectBucket{}, fmt.Errorf("%w: %q", ErrNonAbsoluteProjectPath, projectPath)
	}

	projectPath = filepath.Clean(projectPath)

	return ProjectBucket{
		BaseDir:     baseDir,
		ProjectPath: projectPath,
	}, nil
}

func (p ProjectBucket) Slug() string {
	return CleanName(filepath.Base(p.ProjectPath))
}

func (p ProjectBucket) Hash() string {
	sum := sha256.Sum256([]byte(p.ProjectPath))
	return hex.EncodeToString(sum[:])[:12]
}

func (p ProjectBucket) Name() string {
	return p.Slug() + "-" + p.Hash()
}

func (p ProjectBucket) Path() string {
	return filepath.Join(p.BaseDir, p.Name())
}

func (p ProjectBucket) FilePath(name string) string {
	return filepath.Join(p.Path(), name)
}

func CleanName(input string) string {
	var sb strings.Builder

	for _, r := range strings.ToLower(input) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			sb.WriteRune(r)
		} else {
			sb.WriteRune('_')
		}
	}

	trimmed := strings.TrimRight(sb.String(), "_")

	return strings.ToLower(trimmed)
}

func NewSessionID(sessionName string) string {
	timeStamp := time.Now().UTC().Format("20060102T150405")
	sessionSlug := CleanName(sessionName)

	return fmt.Sprintf("%s-%s-%s", timeStamp, sessionSlug, utils.RandID(8))
}

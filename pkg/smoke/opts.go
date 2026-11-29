package smoke

import (
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/cneill/smoke/internal/uimsg"
	"github.com/cneill/smoke/pkg/config"
	"github.com/cneill/smoke/pkg/fs"
	"github.com/cneill/smoke/pkg/llms"
)

// OptFunc is used to configure aspects of Smoke.
type OptFunc func(smoke *Smoke) (*Smoke, error)

// WithProjectPath sets the directory we'll work from.
func WithProjectPath(path string, noGit bool) OptFunc {
	return func(smoke *Smoke) (*Smoke, error) {
		resolvedPath, err := fs.ResolveProjectPath(path, noGit)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve project path: %w", err)
		}

		if !noGit {
			if absPath, err := filepath.Abs(path); err == nil {
				if evalPath, err := filepath.EvalSymlinks(absPath); err == nil && evalPath != resolvedPath {
					slog.Info("using root of git repository as project path", "supplied_path", path, "repo_root", resolvedPath)
				}
			}
		}

		smoke.projectPath = resolvedPath

		return smoke, nil
	}
}

func WithConfig(config *config.Config) OptFunc {
	return func(smoke *Smoke) (*Smoke, error) {
		smoke.config = config
		return smoke, nil
	}
}

// WithSessionName configures the name of the main session.
func WithSessionName(name string) OptFunc {
	return func(smoke *Smoke) (*Smoke, error) {
		smoke.sessionMutex.Lock()
		defer smoke.sessionMutex.Unlock()

		smoke.mainSessionName = name

		return smoke, nil
	}
}

// WithSessionID configures the unique identifier for this run, used to match the initial plan ID to the log file.
func WithSessionID(id string) OptFunc {
	return func(smoke *Smoke) (*Smoke, error) {
		smoke.sessionID = id
		return smoke, nil
	}
}

// WithDebug sets the logging level to debug.
func WithDebug(value bool) OptFunc {
	return func(smoke *Smoke) (*Smoke, error) {
		smoke.debug = value
		return smoke, nil
	}
}

// WithOneShot configures Smoke for a single non-interactive, read-only request. Plans, skills, the ask manager, MCP
// clients, and commands are not set up.
func WithOneShot() OptFunc {
	return func(smoke *Smoke) (*Smoke, error) {
		smoke.oneShot = true
		return smoke, nil
	}
}

// WithLLMConfig validates the LLM config and sets up the [llms.LLM] we'll work with. This option must come after
// WithProjectPath and WithSessionName.
func WithLLMConfig(config *llms.Config) OptFunc {
	return func(smoke *Smoke) (*Smoke, error) {
		if err := config.OK(); err != nil {
			return nil, fmt.Errorf("LLM config: %w", err)
		}

		smoke.llmConfig = config

		return smoke, nil
	}
}

// WithTeaEmitter allows us to inject messages straight into Bubbletea's event loop rather than round-tripping.
// NOTE: This has to be injected *after* Smoke is first set up, because we need the ui model (which relies on Smoke) to
// be set up before we can get an emitter for the Bubbletea Program running its event loop.
func WithTeaEmitter(emitter uimsg.TeaEmitter) OptFunc {
	return func(smoke *Smoke) (*Smoke, error) {
		smoke.teaEmitter = emitter

		session := smoke.getMainSession()
		if session != nil {
			slog.Debug("SETTING TEA EMITTER ON SESSION TOOLS MANAGER _AFTER_ SETUP")
			session.Tools.SetTeaEmitter(emitter)
		}

		return smoke, nil
	}
}

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cneill/smoke/internal/log"
	"github.com/cneill/smoke/internal/version"
	"github.com/cneill/smoke/pkg/config"
	"github.com/cneill/smoke/pkg/fs"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/models/ui"
	"github.com/cneill/smoke/pkg/providers"
	"github.com/cneill/smoke/pkg/smoke"
	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

var (
	ErrInit    = errors.New("initialization")
	ErrOneShot = errors.New("one-shot")
)

func validate(cmd *cli.Command) error {
	provider := strings.ToLower(cmd.String(FlagProvider))

	_, err := providers.All().Details(provider)
	if err != nil {
		return fmt.Errorf("failed to look up provider %q: %w", provider, err)
	}

	keyInfo := apiKeyInfos[provider]
	if keyInfo.apiKeyFlag != "" && cmd.String(keyInfo.apiKeyFlag) == "" {
		return fmt.Errorf("must supply --%s flag or $%s environment variable", keyInfo.apiKeyFlag, keyInfo.apiKeyEnvVar)
	}

	args := cmd.Args()
	if args.Len() > 1 {
		return fmt.Errorf("must supply one project directory as an argument (or none for CWD)")
	}

	return nil
}

func getRawProjectPath(cmd *cli.Command) (string, error) {
	args := cmd.Args()
	if args.Len() > 0 {
		return args.First(), nil
	}

	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("failed to get current working directory: %w", err)
	}

	return cwd, nil
}

func setupLogFile(cmd *cli.Command, sessionID string) (*os.File, error) {
	level := slog.LevelInfo
	if cmd.Bool(FlagDebug) {
		level = slog.LevelDebug
	}

	if sessionID == "" {
		sessionID = fs.NewSessionID(cmd.String(FlagSessionName))
	}

	rawProjectPath, err := getRawProjectPath(cmd)
	if err != nil {
		return nil, err
	}

	projectPath, err := fs.ResolveProjectPath(rawProjectPath, cmd.Bool(FlagNoGit))
	if err != nil {
		return nil, fmt.Errorf("failed to resolve project path: %w", err)
	}

	logsDir, err := config.GetLogsDirPath()
	if err != nil {
		return nil, fmt.Errorf("failed to get logs directory: %w", err)
	}

	bucket, err := fs.NewProjectBucket(logsDir, projectPath)
	if err != nil {
		return nil, fmt.Errorf("failed to create log bucket: %w", err)
	}

	if err := os.MkdirAll(bucket.Path(), 0o755); err != nil {
		return nil, fmt.Errorf("failed to create log bucket directory %q: %w", bucket.Path(), err)
	}

	logFilePath := bucket.FilePath(sessionID + ".jsonl")

	logFile, err := os.OpenFile(logFilePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("failed to open log file: %w", err)
	}

	log.Setup(logFile, level)

	return logFile, nil
}

func getLLMConfig(cmd *cli.Command) (*llms.Config, error) {
	provider := strings.ToLower(cmd.String(FlagProvider))

	details, err := providers.All().Details(provider)
	if err != nil {
		return nil, fmt.Errorf("failed to look up provider %q: %w", provider, err)
	}

	info, err := details.ModelInfo(cmd.String(FlagModel))
	if err != nil {
		if errors.Is(err, providers.ErrModelRequired) {
			return nil, fmt.Errorf("failed to select model for provider %q: %w: use --%s", provider, err, FlagModel)
		}

		return nil, fmt.Errorf("failed to select model for provider %q: %w", provider, err)
	}

	effort, err := details.Effort(cmd.String(FlagEffort))
	if err != nil {
		return nil, fmt.Errorf("invalid effort for provider %q: %w", provider, err)
	}

	keyInfo := apiKeyInfos[provider]

	llmConfig := &llms.Config{
		APIKey:      cmd.String(keyInfo.apiKeyFlag),
		BaseURL:     cmd.String(keyInfo.baseURLFlag),
		Effort:      effort,
		MaxTokens:   cmd.Int64(FlagMaxTokens),
		ModelInfo:   info,
		NoStream:    cmd.Bool(FlagNoStream),
		Temperature: cmd.Float64(FlagTemperature),
	}

	return llmConfig, nil
}

func getSmokeInstance(ctx context.Context, cmd *cli.Command, extraOpts ...smoke.OptFunc) (*smoke.Smoke, error) {
	projectPath, err := getRawProjectPath(cmd)
	if err != nil {
		return nil, err
	}

	sessionName := cmd.String(FlagSessionName)

	loadedConfig, err := config.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	llmConfig, err := getLLMConfig(cmd)
	if err != nil {
		return nil, fmt.Errorf("failed to set up LLM configuration: %w", err)
	}

	opts := append([]smoke.OptFunc{
		smoke.WithConfig(loadedConfig),
		smoke.WithDebug(cmd.Bool(FlagDebug)),
		smoke.WithProjectPath(projectPath, cmd.Bool(FlagNoGit)),
		smoke.WithSessionName(sessionName),
		smoke.WithLLMConfig(llmConfig),
	}, extraOpts...)

	smokeInstance, err := smoke.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to set up smoke: %w", err)
	}

	return smokeInstance, nil
}

func run(ctx context.Context, cmd *cli.Command) error {
	if err := validate(cmd); err != nil {
		return fmt.Errorf("%w: flag validation error: %w", ErrInit, err)
	}

	// Piped stdin means a non-interactive one-shot prompt. This must happen before the log file is created.
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return runOneShot(ctx, cmd)
	}

	sessionID := fs.NewSessionID(cmd.String(FlagSessionName))

	logFile, err := setupLogFile(cmd, sessionID)
	if err != nil {
		return fmt.Errorf("%w: failed to set up log file: %w", ErrInit, err)
	}

	defer func() {
		if err := logFile.Close(); err != nil {
			fmt.Printf("failed to close log file: %v\n", err)
		}
	}()

	smokeInstance, err := getSmokeInstance(ctx, cmd, smoke.WithSessionID(sessionID))
	if err != nil {
		return fmt.Errorf("%w: failed to set up smoke controller: %w", ErrInit, err)
	}

	// Run the Bubbletea loop
	uiOpts := &ui.Opts{
		Smoke: smokeInstance,
	}

	uiModel, err := ui.New(uiOpts)
	if err != nil {
		return fmt.Errorf("%w: failed to set up UI: %w", ErrInit, err)
	}

	program := tea.NewProgram(uiModel, tea.WithAltScreen(), tea.WithReportFocus(), tea.WithMouseCellMotion())

	// Give Smoke the ability to send messages directly into the bubbletea event loop.
	if _, err := smokeInstance.Update(ctx, smoke.WithTeaEmitter(program.Send)); err != nil {
		return fmt.Errorf("%w: failed to update smoke controller with bubbletea emitter: %w", ErrInit, err)
	}

	finalModel, err := program.Run()
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}

	// The alt screen is cleared on exit, so dump the full history to leave it in the user's scrollback.
	if finalUI, ok := finalModel.(*ui.Model); ok {
		fmt.Println(finalUI.Banner())
		fmt.Print(finalUI.HistoryContent())
	}

	return nil
}

func main() {
	command := &cli.Command{
		Name: "smoke",
		Description: "An agentic coding assistant for the Go programming language that operates within a single git " +
			"repository.",
		Usage:     "A coding assistant for Gophers",
		UsageText: "smoke [global options] [project path]",
		Flags:     flags(),
		Action:    run,
		OnUsageError: func(_ context.Context, _ *cli.Command, err error, _ bool) error {
			return fmt.Errorf("%w: %w", ErrInit, err)
		},
		Version: version.String(),
	}

	err := command.Run(context.TODO(), os.Args)
	if err != nil {
		if errors.Is(err, ErrInit) {
			if helpErr := cli.ShowAppHelp(command); helpErr != nil {
				fmt.Printf("error: %v\n", helpErr)
				os.Exit(1)
			}

			fmt.Printf("error: %v\n", err)
			os.Exit(1)
		}

		if errors.Is(err, ErrOneShot) {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}

		panic(fmt.Errorf("error: %w", err))
	}
}

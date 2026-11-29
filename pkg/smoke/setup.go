package smoke

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/cneill/smoke/pkg/ask"
	"github.com/cneill/smoke/pkg/commands"
	cmdhandlers "github.com/cneill/smoke/pkg/commands/handlers"
	"github.com/cneill/smoke/pkg/llmctx/agentsmd"
	"github.com/cneill/smoke/pkg/llmctx/modes"
	"github.com/cneill/smoke/pkg/llmctx/skills"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/mcp"
	"github.com/cneill/smoke/pkg/plan"
	"github.com/cneill/smoke/pkg/providers/chatgpt"
	"github.com/cneill/smoke/pkg/providers/claude"
	"github.com/cneill/smoke/pkg/providers/gemini"
	"github.com/cneill/smoke/pkg/providers/grok"
	"github.com/cneill/smoke/pkg/providers/ollama"
)

func (s *Smoke) setup(ctx context.Context) error {
	if err := s.OK(); err != nil {
		return fmt.Errorf("%w: %w", ErrOptions, err)
	}

	if s.oneShot {
		return s.setupOneShot(ctx)
	}

	if err := s.setupPlanManager(); err != nil {
		return fmt.Errorf("failed to set up plan manager for smoke: %w", err)
	}

	s.setupAgentsmd()
	s.setupSkills()

	if err := s.setupLLM(); err != nil {
		return fmt.Errorf("failed to set up LLM: %w", err)
	}

	s.setupAskManager()

	if err := s.setupMCPClients(ctx); err != nil {
		return fmt.Errorf("failed to set up MCP clients: %w", err)
	}

	if err := s.setupSession(ctx, modes.DefaultMode()); err != nil {
		return fmt.Errorf("failed to set up main smoke session: %w", err)
	}

	if err := s.setupCommands(); err != nil {
		return fmt.Errorf("failed to set up commands: %w", err)
	}

	return nil
}

// setupOneShot performs the minimal setup needed for a non-interactive one-shot request. It skips plans, skills, the
// ask manager, MCP clients, and commands so that nothing is written to disk and startup stays fast.
func (s *Smoke) setupOneShot(ctx context.Context) error {
	s.setupAgentsmd()

	if err := s.setupLLM(); err != nil {
		return fmt.Errorf("failed to set up LLM: %w", err)
	}

	if err := s.setupSession(ctx, modes.ModeOneShot); err != nil {
		return fmt.Errorf("failed to set up one-shot session: %w", err)
	}

	return nil
}

func (s *Smoke) setupPlanManager() error {
	store, err := plan.NewStore(s.projectPath)
	if err != nil {
		return fmt.Errorf("failed to initialize plan store: %w", err)
	}

	s.planStore = store

	if err := s.startPlan(s.sessionID); err != nil {
		return fmt.Errorf("failed to start fresh plan: %w", err)
	}

	return nil
}

func (s *Smoke) setupAgentsmd() {
	s.agentsmdCatalog = agentsmd.Discover(s.projectPath)
}

func (s *Smoke) setupSkills() {
	s.skillCatalog = skills.Discover(s.projectPath)
}

func (s *Smoke) setupLLM() error {
	var (
		llm llms.LLM
		err error
	)

	switch s.llmConfig.ModelInfo.Provider {
	case llms.LLMTypeChatGPT:
		llm, err = chatgpt.New(s.llmConfig)
	case llms.LLMTypeClaude:
		llm, err = claude.New(s.llmConfig)
	case llms.LLMTypeGemini:
		llm, err = gemini.New(s.llmConfig)
	case llms.LLMTypeGrok:
		llm, err = grok.New(s.llmConfig)
	case llms.LLMTypeOllama:
		llm, err = ollama.New(s.llmConfig)
	default:
		err = fmt.Errorf("unknown provider: %s", s.llmConfig.ModelInfo.Provider)
	}

	if err != nil {
		return fmt.Errorf("%w: %w", ErrOptions, err)
	}

	s.llm = llm

	return nil
}

// setupAskManager ensures that the askManager, and thus the ask Tool, have a bubbletea emitter to send
// messages to the UI
func (s *Smoke) setupAskManager() {
	manager := ask.NewManager()
	manager.SetOnBegin(func(req ask.RequestMessage) {
		if s.teaEmitter == nil {
			return
		}

		s.teaEmitter(req)
	})

	s.askManager = manager
}

func (s *Smoke) setupSession(ctx context.Context, mode modes.Mode) error {
	slog.Debug("setting up main session", "name", s.mainSessionName, "mode", mode)

	toolManager, err := s.NewToolManager(ctx, mode)
	if err != nil {
		return fmt.Errorf("failed to set up tools manager for main smoke session: %w", err)
	}

	systemPrompt, err := s.SystemPrompt(mode)
	if err != nil {
		return fmt.Errorf("failed to get system prompt during setup: %w", err)
	}

	session, err := llms.NewSession(&llms.SessionOpts{
		Name:            s.mainSessionName,
		SystemMessage:   systemPrompt,
		SystemAsMessage: s.llm.RequiresSessionSystem(),
		Tools:           toolManager,
		Mode:            mode,
		Config:          s.llmConfig,
	})
	if err != nil {
		return fmt.Errorf("failed to initialize main smoke session: %w", err)
	}

	s.sessionMutex.Lock()

	s.sessions[s.mainSessionName] = session

	s.sessionMutex.Unlock()

	return nil
}

func (s *Smoke) setupMCPClients(ctx context.Context) error {
	if s.config == nil || s.config.MCP == nil {
		slog.Debug("no MCP configuration defined")
		return nil
	}

	clients := []*mcp.CommandClient{}

	for _, serverConfig := range s.config.MCP.Servers {
		// Don't initialize clients for servers the user has disabled
		if !serverConfig.Enabled {
			slog.Debug("MCP server is disabled", "name", serverConfig.Name)
			continue
		}

		opts := &mcp.CommandClientOpts{
			MCPServer: serverConfig,
			Directory: s.projectPath,
		}

		client, err := mcp.NewCommandClient(ctx, opts)
		if err != nil {
			return fmt.Errorf("failed to set up MCP client %q: %w", opts.Name, err)
		}

		clients = append(clients, client)
	}

	s.mcpClients = clients

	return nil
}

func (s *Smoke) setupCommands() error {
	s.commands = commands.NewManager(s.projectPath)
	s.commands.SetTeaEmitter(s.teaEmitter)

	for commandName, initializer := range cmdhandlers.AllCommands() {
		if err := s.commands.Register(commandName, initializer); err != nil {
			return fmt.Errorf("failed to set up command %q: %w", commandName, err)
		}
	}

	return nil
}

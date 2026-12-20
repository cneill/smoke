package smoke //nolint:testpackage

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cneill/smoke/pkg/llmctx/modes"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/plan"
	"github.com/cneill/smoke/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingTool struct {
	calls *atomic.Int64
}

func (r recordingTool) Name() string             { return "recording_tool" }
func (r recordingTool) Description() string      { return "recording tool" }
func (r recordingTool) Examples() tools.Examples { return nil }
func (r recordingTool) Params() tools.Params {
	return tools.Params{
		{
			Key:      "path",
			Type:     tools.ParamTypeString,
			Required: true,
		},
	}
}

func (r recordingTool) Run(context.Context, tools.Args) (*tools.Output, error) {
	r.calls.Add(1)
	return &tools.Output{Text: "executed"}, nil
}

func testSession(t *testing.T, manager *tools.Manager) *llms.Session {
	t.Helper()

	session, err := llms.NewSession(&llms.SessionOpts{
		Name:          "test-session",
		SystemMessage: "system",
		Tools:         manager,
		Mode:          modes.ModeWork,
		Config: &llms.Config{
			ModelInfo: llms.ModelInfo{Provider: llms.LLMTypeChatGPT, Model: "test-model"},
		},
	})
	require.NoError(t, err)

	return session
}

func TestInvalidArgsReturnFeedback(t *testing.T) {
	t.Parallel()

	t.Run("bad_json", func(t *testing.T) {
		t.Parallel()

		calls := &atomic.Int64{}
		manager, err := tools.NewManager(&tools.ManagerOpts{
			ProjectPath: t.TempDir(),
			SessionName: "test-session",
		})
		require.NoError(t, err)
		manager.SetTools(recordingTool{calls: calls})

		toolCall := llms.ToolCall{
			ID:        "call_123",
			Name:      "recording_tool",
			RawArgs:   `{"path":`,
			ArgsError: "failed to parse arguments for tool call to tool \"recording_tool\": invalid JSON: unexpected EOF",
		}

		msg := toolCallResultMessage(context.Background(), testSession(t, manager), toolCall)

		assert.Equal(t, int64(0), calls.Load(), "invalid arguments should not execute the tool")
		assert.Equal(t, llms.RoleTool, msg.Role)
		toolCalls := msg.ToolCalls()
		require.Len(t, toolCalls, 1)
		assert.Equal(t, toolCall, toolCalls[0])
		assert.Contains(t, msg.TextContent(), "could not be executed because its arguments were invalid")
		assert.Contains(t, msg.TextContent(), toolCall.ArgsError)
		assert.Contains(t, msg.TextContent(), toolCall.RawArgs)
		assert.Equal(t, toolCall.ArgsError, msg.Error)
	})

	t.Run("invalid_params", func(t *testing.T) {
		t.Parallel()

		calls := &atomic.Int64{}
		manager, err := tools.NewManager(&tools.ManagerOpts{
			ProjectPath: t.TempDir(),
			SessionName: "test-session",
		})
		require.NoError(t, err)

		rt := recordingTool{calls: calls}
		manager.SetTools(rt)

		rawArgs := `{"not_path": "something"}`
		_, argsErr := manager.GetArgs(rt.Name(), []byte(rawArgs))
		require.Error(t, argsErr)
		require.ErrorContains(t, argsErr, "unknown argument keys: not_path")

		toolCall := llms.ToolCall{
			ID:        "call_123",
			Name:      rt.Name(),
			RawArgs:   rawArgs,
			ArgsError: argsErr.Error(),
		}

		msg := toolCallResultMessage(context.Background(), testSession(t, manager), toolCall)

		assert.Equal(t, int64(0), calls.Load(), "invalid arguments should not execute the tool")
		assert.Equal(t, llms.RoleTool, msg.Role)
		toolCalls := msg.ToolCalls()
		require.Len(t, toolCalls, 1)
		assert.Equal(t, toolCall, toolCalls[0])
		assert.Contains(t, msg.TextContent(), "could not be executed because its arguments were invalid")
		assert.Contains(t, msg.TextContent(), toolCall.ArgsError)
		assert.Contains(t, msg.TextContent(), toolCall.RawArgs)
		assert.Equal(t, toolCall.ArgsError, msg.Error)
	})
}

func TestToolCallResultMessageValidArgsExecutesTool(t *testing.T) {
	t.Parallel()

	calls := &atomic.Int64{}
	manager, err := tools.NewManager(&tools.ManagerOpts{
		ProjectPath: t.TempDir(),
		SessionName: "test-session",
	})
	require.NoError(t, err)
	manager.SetTools(recordingTool{calls: calls})

	toolCall := llms.ToolCall{
		ID:   "call_123",
		Name: "recording_tool",
		Args: tools.Args{"path": "README.md"},
	}

	msg := toolCallResultMessage(context.Background(), testSession(t, manager), toolCall)

	assert.Equal(t, int64(1), calls.Load())
	assert.Equal(t, "executed", msg.TextContent())
	assert.Empty(t, msg.Error)
}

func TestSetSessionEmitsUsageUpdate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		inputTokens       int64
		outputTokens      int64
		wantContextWindow int64
	}{
		{
			name:              "new session resets context usage to zero",
			wantContextWindow: 0,
		},
		{
			name:              "loaded session emits existing context usage",
			inputTokens:       300,
			outputTokens:      150,
			wantContextWindow: 450,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			manager, err := tools.NewManager(&tools.ManagerOpts{
				ProjectPath: t.TempDir(),
				SessionName: "test-session",
			})
			require.NoError(t, err)

			emitted := make(chan tea.Msg, 1)
			smokeInstance := &Smoke{
				mainSessionName: "main",
				sessions:        map[string]*llms.Session{},
				teaEmitter: func(msg tea.Msg) {
					emitted <- msg
				},
			}

			newSession := testSession(t, manager)
			if test.inputTokens > 0 || test.outputTokens > 0 {
				newSession.UpdateUsage(test.inputTokens, test.outputTokens)
			}

			require.NoError(t, smokeInstance.SetSession(newSession))

			select {
			case msg := <-emitted:
				usageMsg, ok := msg.(UsageUpdateMessage)
				require.True(t, ok, "expected UsageUpdateMessage, got %T", msg)
				assert.Equal(t, test.wantContextWindow, usageMsg.ContextWindowTokens)
			case <-time.After(time.Second):
				t.Fatal("timed out waiting for UsageUpdateMessage")
			}
		})
	}
}

func TestSetupPlanManagerUsesSessionIDAndStartNewPlanGeneratesFreshID(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	const sessionID = "20261128T220000-main-deadbeef"

	smokeInstance := &Smoke{
		projectPath:     t.TempDir(),
		mainSessionName: "main",
		sessionID:       sessionID,
	}

	require.NoError(t, smokeInstance.setupPlanManager())
	assert.Equal(t, sessionID, smokeInstance.CurrentPlan().PlanID)

	require.NoError(t, smokeInstance.StartNewPlan())
	assert.NotEmpty(t, smokeInstance.CurrentPlan().PlanID)
	assert.NotEqual(t, sessionID, smokeInstance.CurrentPlan().PlanID)
}

func TestCurrentPlanReflectsMetadataUpdates(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	store, err := plan.NewStore(t.TempDir())
	require.NoError(t, err)

	manager, metadata, err := store.NewLazyManager("main", "")
	require.NoError(t, err)

	smokeInstance := &Smoke{}
	smokeInstance.setActivePlan(manager, metadata)

	name := "Migrate Authentication to JWT Tokens"
	description := "Replace session cookies with signed JWTs."
	require.NoError(t, manager.UpdateMetadata(plan.MetadataUpdate{Name: &name, Description: &description}))

	current := smokeInstance.CurrentPlan()
	assert.Equal(t, metadata.PlanID, current.PlanID)
	assert.Equal(t, name, current.Name)
	assert.Equal(t, description, current.Description)
}

func TestCurrentPlanFallsBackToActivePlanWithoutManager(t *testing.T) {
	t.Parallel()

	smokeInstance := &Smoke{activePlan: plan.Metadata{PlanID: "plan-1", Name: "Fallback Plan"}}
	assert.Equal(t, "Fallback Plan", smokeInstance.CurrentPlan().Name)
}

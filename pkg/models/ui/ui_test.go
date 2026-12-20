package ui //nolint:testpackage // exercises unexported handlers without a full smoke controller

import (
	"testing"

	"github.com/cneill/smoke/internal/uimsg"
	"github.com/cneill/smoke/pkg/ask"
	"github.com/cneill/smoke/pkg/commands"
	"github.com/cneill/smoke/pkg/fs"
	"github.com/cneill/smoke/pkg/llmctx/skills"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/models/history"
	"github.com/cneill/smoke/pkg/models/input"
	planPkg "github.com/cneill/smoke/pkg/plan"
	"github.com/cneill/smoke/pkg/smoke"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHandleSmokeMessageAppliesHistoryInOrder verifies that conversation messages are applied to history synchronously,
// in the order they are received. Returned commands are deliberately never executed: if any content update were
// deferred to a tea.Cmd, it could land after later reasoning deltas and wipe the accumulated reasoning bubble.
func TestHandleSmokeMessageAppliesHistoryInOrder(t *testing.T) { //nolint:funlen
	t.Parallel()

	llmInfo := &llms.LLMInfo{Type: llms.LLMTypeChatGPT, ModelName: "gpt-5"}
	assistantMsg := func(text string) *llms.Message {
		return llms.NewMessage(
			llms.WithID("assistant-1"),
			llms.WithRole(llms.RoleAssistant),
			llms.WithLLMInfo(llmInfo),
			llms.WithTextContent(text),
		)
	}

	steps := []struct {
		name         string
		msg          smoke.Message
		wantContains []string
		wantExcludes []string
	}{
		{
			name:         "first reasoning delta shows bubble",
			msg:          smoke.AssistantReasoningDeltaMessage{LLMInfo: llmInfo, Text: "Inspecting"},
			wantContains: []string{"Inspecting", "Reasoning summary"},
		},
		{
			name:         "second reasoning delta is appended",
			msg:          smoke.AssistantReasoningDeltaMessage{LLMInfo: llmInfo, Text: " the repo"},
			wantContains: []string{"Inspecting the repo"},
		},
		{
			name:         "tool results replace reasoning immediately",
			msg:          smoke.ToolCallResponseMessage{Messages: []*llms.Message{toolResultMsg()}},
			wantContains: []string{"tool output here"},
			wantExcludes: []string{"Inspecting the repo", "Reasoning summary"},
		},
		{
			name:         "new reasoning after tool results starts fresh",
			msg:          smoke.AssistantReasoningDeltaMessage{LLMInfo: llmInfo, Text: "Drafting reply"},
			wantContains: []string{"tool output here", "Drafting reply"},
			wantExcludes: []string{"Inspecting the repo"},
		},
		{
			name:         "streamed text replaces reasoning immediately",
			msg:          smoke.AssistantUpdatedStreamMessage{Message: assistantMsg("Partial answer")},
			wantContains: []string{"Partial answer"},
			wantExcludes: []string{"Drafting reply", "Reasoning summary"},
		},
		{
			name:         "reasoning after streamed text is not wiped by the earlier stream update",
			msg:          smoke.AssistantReasoningDeltaMessage{LLMInfo: llmInfo, Text: "Double checking"},
			wantContains: []string{"Partial answer", "Double checking"},
		},
		{
			name:         "final response replaces reasoning",
			msg:          smoke.AssistantResponseMessage{Message: assistantMsg("Partial answer, now complete")},
			wantContains: []string{"Partial answer, now complete"},
			wantExcludes: []string{"Double checking"},
		},
		{
			name:         "late reasoning before turn end is shown",
			msg:          smoke.AssistantReasoningDeltaMessage{LLMInfo: llmInfo, Text: "Trailing thought"},
			wantContains: []string{"Trailing thought"},
		},
		{
			name:         "turn end clears reasoning but keeps history",
			msg:          smoke.AssistantTurnEndedMessage{},
			wantContains: []string{"Partial answer, now complete", "tool output here"},
			wantExcludes: []string{"Trailing thought", "Reasoning summary"},
		},
		{
			name:         "conversation errors are applied immediately",
			msg:          smoke.AssistantResponseMessage{Err: uimsg.ToError(assert.AnError)},
			wantContains: []string{assert.AnError.Error()},
		},
	}

	model := testModel(t)

	for _, step := range steps {
		_ = model.handleSmokeMessage(step.msg)
		view := model.history.View()

		for _, want := range step.wantContains {
			assert.Contains(t, view, want, step.name)
		}

		for _, exclude := range step.wantExcludes {
			assert.NotContains(t, view, exclude, step.name)
		}
	}
}

func TestHandleAskRequestAppliesHistorySynchronously(t *testing.T) {
	t.Parallel()

	model := testModel(t)
	llmInfo := &llms.LLMInfo{Type: llms.LLMTypeClaude, ModelName: "claude-sonnet"}

	_ = model.handleSmokeMessage(smoke.AssistantReasoningDeltaMessage{LLMInfo: llmInfo, Text: "Need user input"})
	require.Contains(t, model.history.View(), "Need user input")

	// The returned command is deliberately not executed; the question must already be visible.
	_ = model.handleAskMessage(ask.RequestMessage{Question: "Which database?", Options: []string{"Postgres", "SQLite"}})

	view := model.history.View()
	assert.Contains(t, view, "Which database?")
	assert.NotContains(t, view, "Need user input", "the question should replace the active reasoning bubble")
	assert.False(t, model.input.Waiting())
}

func TestPlanMetadataFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		metadata planPkg.Metadata
		expected []uimsg.HistoryField
	}{
		{
			name: "named plan with description",
			metadata: planPkg.Metadata{
				Name:        "Migrate Authentication",
				Description: "Replace session cookies with signed JWTs.",
				PlanID:      "plan-1",
				SessionName: "main",
				LogPath:     "/tmp/plans/plan-1.jsonl",
			},
			expected: []uimsg.HistoryField{
				{Label: "Name", Value: "Migrate Authentication"},
				{Label: "Description", Value: "Replace session cookies with signed JWTs."},
				{Label: "Plan ID", Value: "plan-1"},
				{Label: "Session", Value: "main"},
				{Label: "Project", Value: ""},
				{Label: "Log path", Value: "/tmp/plans/plan-1.jsonl"},
			},
		},
		{
			name:     "unnamed plan omits name and description",
			metadata: planPkg.Metadata{PlanID: "plan-2", SessionName: "main"},
			expected: []uimsg.HistoryField{
				{Label: "Plan ID", Value: "plan-2"},
				{Label: "Session", Value: "main"},
				{Label: "Project", Value: ""},
				{Label: "Log path", Value: ""},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.expected, planMetadataFields(test.metadata))
		})
	}
}

func TestResumedMessage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		metadata planPkg.Metadata
		expected string
	}{
		{
			name:     "named plan",
			metadata: planPkg.Metadata{PlanID: "plan-1", Name: "Migrate Authentication"},
			expected: `Resumed plan "Migrate Authentication" (plan-1).`,
		},
		{
			name:     "unnamed plan",
			metadata: planPkg.Metadata{PlanID: "plan-1"},
			expected: "Resumed plan plan-1.",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.expected, resumedMessage(test.metadata))
		})
	}
}

func testModel(t *testing.T) *Model {
	t.Helper()

	historyModel, err := history.New(&history.Opts{Width: 100, Height: 60, InitContent: "Init banner"})
	require.NoError(t, err)

	inputModel, err := input.New(&input.Opts{
		Width:            100,
		Height:           2,
		MaxHeight:        5,
		CommandCompleter: func(string) []commands.Command { return nil },
		SkillCompleter:   func(string) []*skills.Skill { return nil },
		PathCompleter:    func(string) []fs.PathMatch { return nil },
	})
	require.NoError(t, err)

	return &Model{history: historyModel, input: inputModel}
}

func toolResultMsg() *llms.Message {
	return llms.NewMessage(
		llms.WithID("tool-1"),
		llms.WithRole(llms.RoleTool),
		llms.WithTextContent("tool output here"),
		llms.WithToolCalls(llms.ToolCall{ID: "call-1", Name: "read_file"}),
	)
}

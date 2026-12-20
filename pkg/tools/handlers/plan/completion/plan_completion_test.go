package plancompletion_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/cneill/smoke/pkg/tools"
	plancompletion "github.com/cneill/smoke/pkg/tools/handlers/plan/completion"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newCompletionTool(t *testing.T, manager *plan.Manager) tools.Tool {
	t.Helper()

	tool, err := plancompletion.New(".", "test")
	require.NoError(t, err)

	wantsPlanManager, ok := tool.(tools.WantsPlanManager)
	require.True(t, ok, "expected the plan_completion tool to accept a plan manager")
	wantsPlanManager.SetPlanManager(manager)

	return tool
}

func TestPlanCompletionReportsStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		status      string
		expectLabel string
	}{
		{name: "success default", expectLabel: "completed"},
		{name: "failed", status: string(plan.CompletionStatusFailed), expectLabel: "failed"},
		{name: "partial", status: string(plan.CompletionStatusPartial), expectLabel: "partially completed"},
		{name: "obsolete", status: string(plan.CompletionStatusObsolete), expectLabel: "obsolete"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			manager := plan.NewManager(&bytes.Buffer{})
			require.NoError(t, manager.HandleItem(plan.NewTaskItem("task1", "task", plan.OperationAdd).ToUnion()))

			tool := newCompletionTool(t, manager)

			args := tools.Args{
				"task_ids": []any{"task1"},
				"content":  "note",
			}

			if test.status != "" {
				args["status"] = test.status
			}

			out, err := tool.Run(context.Background(), args)
			require.NoError(t, err)
			assert.Contains(t, out.Text, test.expectLabel)
			assert.Contains(t, out.Text, "task1")
		})
	}
}

func TestPlanCompletionValidatesTaskIDs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		taskIDs       []any
		seedContext   bool
		errorContains string
		errorIs       error
	}{
		{
			name:          "unknown task ID",
			taskIDs:       []any{"ghost"},
			errorContains: `ID "ghost" does not exist`,
			errorIs:       tools.ErrArguments,
		},
		{
			name:          "context ID is not a task",
			taskIDs:       []any{"ctx_1"},
			seedContext:   true,
			errorContains: `ID "ctx_1" is a context item, not a task item`,
			errorIs:       tools.ErrArguments,
		},
		{
			name:          "duplicate task IDs",
			taskIDs:       []any{"task1", "task1"},
			errorContains: "duplicate task IDs: task1",
			// duplicates are rejected by the completion item validation in the plan manager
			errorIs: nil,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			manager := plan.NewManager(&bytes.Buffer{})
			require.NoError(t, manager.HandleItem(plan.NewTaskItem("task1", "task", plan.OperationAdd).ToUnion()))

			if test.seedContext {
				require.NoError(t, manager.HandleItem(
					plan.NewContextItem(plan.ContextTypeCode, "code", plan.OperationAdd).
						SetID("ctx_1").SetOwners("task1").ToUnion(),
				))
			}

			tool := newCompletionTool(t, manager)

			_, err := tool.Run(context.Background(), tools.Args{
				"task_ids": test.taskIDs,
				"content":  "note",
			})
			require.ErrorContains(t, err, test.errorContains)

			if test.errorIs != nil {
				require.ErrorIs(t, err, test.errorIs)
			}
		})
	}
}

func TestPlanCompletionObsoleteRemovesFromPending(t *testing.T) {
	t.Parallel()

	manager := plan.NewManager(&bytes.Buffer{})
	require.NoError(t, manager.HandleItem(plan.NewTaskItem("task1", "task", plan.OperationAdd).ToUnion()))

	tool := newCompletionTool(t, manager)

	_, err := tool.Run(context.Background(), tools.Args{
		"task_ids": []any{"task1"},
		"content":  "Out of scope per user feedback.",
		"status":   string(plan.CompletionStatusObsolete),
	})
	require.NoError(t, err)

	assert.Empty(t, manager.GetPendingTasks())
}

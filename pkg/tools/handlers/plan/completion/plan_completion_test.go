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

func TestPlanCompletionRecordsStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		status string
		expect plan.CompletionStatus
	}{
		{name: "defaults to success", expect: plan.CompletionStatusSuccess},
		{name: "explicit status", status: string(plan.CompletionStatusPartial), expect: plan.CompletionStatusPartial},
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

			_, err := tool.Run(context.Background(), args)
			require.NoError(t, err)
			assert.Equal(t, test.expect, manager.Completed()["task1"])
		})
	}
}

func TestPlanCompletionValidatesTaskIDs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		taskIDs       []any
		errorContains string
	}{
		{
			name:          "unknown task ID",
			taskIDs:       []any{"task1", "ghost"},
			errorContains: `ID "ghost" does not exist`,
		},
		{
			name:          "context ID is not a task",
			taskIDs:       []any{"ctx_1"},
			errorContains: `ID "ctx_1" is a context item, not a task item`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			manager := plan.NewManager(&bytes.Buffer{})
			require.NoError(t, manager.HandleItem(plan.NewTaskItem("task1", "task", plan.OperationAdd).ToUnion()))

			require.NoError(t, manager.HandleItem(
				plan.NewContextItem(plan.ContextTypeCode, "code", plan.OperationAdd).
					SetID("ctx_1").SetOwners("task1").ToUnion(),
			))

			tool := newCompletionTool(t, manager)

			_, err := tool.Run(context.Background(), tools.Args{
				"task_ids": test.taskIDs,
				"content":  "note",
			})
			require.ErrorIs(t, err, tools.ErrArguments)
			require.ErrorContains(t, err, test.errorContains)
			assert.Empty(t, manager.Completed(), "rejected call should not complete any task")
		})
	}
}

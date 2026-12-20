package planupdate_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/cneill/smoke/pkg/tools"
	planupdate "github.com/cneill/smoke/pkg/tools/handlers/plan/update"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedPlan(t *testing.T) *plan.Manager {
	t.Helper()

	manager := plan.NewManager(&bytes.Buffer{})

	require.NoError(t, manager.HandleItem(
		plan.NewTaskItem("parent_task", "parent task content", plan.OperationAdd).ToUnion(),
	))
	require.NoError(t, manager.HandleItem(
		plan.NewTaskItem("child_task", "child task content", plan.OperationAdd).
			SetParent("parent_task").
			SetDependencies("parent_task").
			ToUnion(),
	))
	require.NoError(t, manager.HandleItem(
		plan.NewContextItem(plan.ContextTypeConstraint, "initial constraint", plan.OperationAdd).
			SetID("ctx_1").
			SetOwners("child_task").
			ToUnion(),
	))

	return manager
}

func newUpdateTool(t *testing.T, manager *plan.Manager) tools.Tool {
	t.Helper()

	tool, err := planupdate.New(".", "test")
	require.NoError(t, err)

	wantsPlanManager, ok := tool.(tools.WantsPlanManager)
	require.True(t, ok, "expected the plan_update tool to accept a plan manager")
	wantsPlanManager.SetPlanManager(manager)

	return tool
}

func TestPlanUpdatePatchSemantics(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		args            tools.Args
		expectedParent  string
		expectedDeps    []string
		expectedContent string
	}{
		{
			name: "omitted fields keep current values",
			args: tools.Args{
				"tasks": []any{map[string]any{"id": "child_task", "content": "updated child content"}},
			},
			expectedParent:  "parent_task",
			expectedDeps:    []string{"parent_task"},
			expectedContent: "updated child content",
		},
		{
			name: "empty dependencies array clears dependencies",
			args: tools.Args{
				"tasks": []any{map[string]any{"id": "child_task", "dependencies": []any{}}},
			},
			expectedParent:  "parent_task",
			expectedDeps:    []string{},
			expectedContent: "child task content",
		},
		{
			name: "empty parent detaches task from its parent",
			args: tools.Args{
				"tasks": []any{map[string]any{"id": "child_task", "parent_id": ""}},
			},
			expectedParent:  "",
			expectedDeps:    []string{"parent_task"},
			expectedContent: "child task content",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			manager := seedPlan(t)
			tool := newUpdateTool(t, manager)

			_, err := tool.Run(context.Background(), test.args)
			require.NoError(t, err)

			item := manager.GetItemByID("child_task")
			require.NotNil(t, item)
			assert.Equal(t, test.expectedContent, item.TaskItem.Content)
			assert.Equal(t, test.expectedParent, item.TaskItem.Parent)
			assert.Equal(t, test.expectedDeps, item.TaskItem.Dependencies)
		})
	}
}

func TestPlanUpdateEmptyOwnersOrphansContext(t *testing.T) {
	t.Parallel()

	manager := seedPlan(t)
	tool := newUpdateTool(t, manager)

	args := tools.Args{
		"context": []any{map[string]any{"id": "ctx_1", "owners": []any{}}},
	}

	out, err := tool.Run(context.Background(), args)
	require.NoError(t, err)
	assert.Contains(t, out.Text, "orphaned", "the caller should be warned about orphaned context")

	item := manager.GetItemByID("ctx_1")
	require.NotNil(t, item)
	assert.Empty(t, item.ContextItem.Owners)
	assert.Equal(t, "initial constraint", item.ContextItem.Content, "omitted fields should keep current values")
}

func TestPlanUpdateBatchAtomicity(t *testing.T) {
	t.Parallel()

	manager := seedPlan(t)
	tool := newUpdateTool(t, manager)

	args := tools.Args{
		"tasks": []any{
			map[string]any{"id": "child_task", "content": "updated child content"},
			map[string]any{"id": "parent_task", "parent_id": "ghost_task"},
		},
	}

	_, err := tool.Run(context.Background(), args)
	require.ErrorContains(t, err, "unknown parent ID")

	child := manager.GetItemByID("child_task")
	require.NotNil(t, child)
	assert.Equal(t, "child task content", child.TaskItem.Content, "earlier updates should not be applied")
}

func TestPlanUpdateRejectsInvalidArguments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		args          tools.Args
		errorContains string
	}{
		{
			name:          "nothing to update",
			args:          tools.Args{},
			errorContains: "nothing to update",
		},
		{
			name: "unknown task ID",
			args: tools.Args{
				"tasks": []any{map[string]any{"id": "ghost_task", "content": "wrong"}},
			},
			errorContains: `ID "ghost_task" does not exist`,
		},
		{
			name: "unknown context ID",
			args: tools.Args{
				"context": []any{map[string]any{"id": "ghost_ctx", "content": "wrong"}},
			},
			errorContains: `ID "ghost_ctx" does not exist`,
		},
		{
			name: "context ID passed in tasks",
			args: tools.Args{
				"tasks": []any{map[string]any{"id": "ctx_1", "content": "wrong type"}},
			},
			errorContains: "not a task",
		},
		{
			name: "task ID passed in context",
			args: tools.Args{
				"context": []any{map[string]any{"id": "child_task", "content": "wrong type"}},
			},
			errorContains: "not a context item",
		},
		{
			name: "duplicate task ID in this call",
			args: tools.Args{
				"tasks": []any{
					map[string]any{"id": "child_task", "content": "updated child content"},
					map[string]any{"id": "child_task", "parent_id": ""},
				},
			},
			errorContains: `duplicate task ID "child_task" in this call`,
		},
		{
			name: "duplicate context ID in this call",
			args: tools.Args{
				"context": []any{
					map[string]any{"id": "ctx_1", "content": "updated constraint"},
					map[string]any{"id": "ctx_1", "owners": []any{}},
				},
			},
			errorContains: `duplicate context ID "ctx_1" in this call`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			manager := seedPlan(t)
			tool := newUpdateTool(t, manager)

			_, err := tool.Run(context.Background(), test.args)
			require.ErrorIs(t, err, tools.ErrArguments)
			require.ErrorContains(t, err, test.errorContains)
		})
	}
}

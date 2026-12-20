package planadd_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/cneill/smoke/pkg/tools"
	planadd "github.com/cneill/smoke/pkg/tools/handlers/plan/add"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAddTool(t *testing.T, manager *plan.Manager) tools.Tool {
	t.Helper()

	tool, err := planadd.New(".", "test")
	require.NoError(t, err)

	wantsPlanManager, ok := tool.(tools.WantsPlanManager)
	require.True(t, ok, "expected the plan_add tool to accept a plan manager")
	wantsPlanManager.SetPlanManager(manager)

	return tool
}

func TestPlanAddRejectsInvalidCalls(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		args          tools.Args
		errorContains string
	}{
		{
			name:          "nothing to add",
			args:          tools.Args{},
			errorContains: "nothing to add",
		},
		{
			// Tasks and context must be submitted as a single batch so a bad context item rejects the tasks too.
			name: "invalid context rejects valid tasks in the same call",
			args: tools.Args{
				"tasks": []any{
					map[string]any{"id": "valid_task", "content": "valid task"},
				},
				"context": []any{
					map[string]any{
						"id":      "ctx",
						"content": "context",
						"type":    string(plan.ContextTypeConstraint),
						"owners":  []any{"ghost_task"},
					},
				},
			},
			errorContains: "unknown owner IDs",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			manager := plan.NewManager(&bytes.Buffer{})
			tool := newAddTool(t, manager)

			_, err := tool.Run(context.Background(), test.args)
			require.ErrorContains(t, err, test.errorContains)
			assert.Empty(t, manager.AllItems(), "failed call should not add any items")
		})
	}
}

func TestPlanAddMapsArgsToItems(t *testing.T) {
	t.Parallel()

	manager := plan.NewManager(&bytes.Buffer{})
	tool := newAddTool(t, manager)

	args := tools.Args{
		"tasks": []any{
			map[string]any{"id": "parent_task", "content": "parent task"},
			map[string]any{
				"id":           "child_task",
				"content":      "child task",
				"parent_id":    "parent_task",
				"dependencies": []any{"parent_task"},
			},
		},
		"context": []any{
			map[string]any{
				"id":      "ctx",
				"content": "context",
				"type":    string(plan.ContextTypeConstraint),
				"owners":  []any{"child_task"},
			},
		},
	}

	_, err := tool.Run(context.Background(), args)
	require.NoError(t, err)

	child := manager.GetItemByID("child_task")
	require.NotNil(t, child)
	assert.Equal(t, "parent_task", child.TaskItem.Parent)
	assert.Equal(t, []string{"parent_task"}, child.TaskItem.Dependencies)

	ctx := manager.GetItemByID("ctx")
	require.NotNil(t, ctx)
	assert.Equal(t, plan.ContextTypeConstraint, ctx.ContextItem.ContextType)
	assert.Equal(t, []string{"child_task"}, ctx.ContextItem.Owners)
}

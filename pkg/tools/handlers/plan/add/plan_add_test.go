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

type planAddErrorTest struct {
	name          string
	args          tools.Args
	errorContains string
}

func runPlanAddErrorTests(t *testing.T, tests []planAddErrorTest) {
	t.Helper()

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			manager := plan.NewManager(&bytes.Buffer{})
			tool := newAddTool(t, manager)

			_, err := tool.Run(context.Background(), test.args)
			require.ErrorContains(t, err, test.errorContains)
			assert.Empty(t, manager.AllItems(), "failed batch should not add any items")
		})
	}
}

func TestPlanAddRejectsInvalidBatchAtomically(t *testing.T) {
	t.Parallel()

	runPlanAddErrorTests(t, []planAddErrorTest{
		{
			name: "task with unknown parent",
			args: tools.Args{
				"tasks": []any{
					map[string]any{"id": "valid_task", "content": "valid task"},
					map[string]any{"id": "invalid_task", "content": "invalid task", "parent_id": "ghost_task"},
				},
			},
			errorContains: "unknown parent ID",
		},
		{
			name: "context with unknown owner",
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
		{
			name: "context with empty owners",
			args: tools.Args{
				"tasks": []any{
					map[string]any{"id": "valid_task", "content": "valid task"},
				},
				"context": []any{
					map[string]any{
						"id":      "ctx",
						"content": "context",
						"type":    string(plan.ContextTypeConstraint),
						"owners":  []any{},
					},
				},
			},
			errorContains: "missing owner IDs",
		},
	})
}

func TestPlanAddRejectsDuplicateIDs(t *testing.T) {
	t.Parallel()

	runPlanAddErrorTests(t, []planAddErrorTest{
		{
			name: "context with an ID that collides with a task",
			args: tools.Args{
				"tasks": []any{
					map[string]any{"id": "valid_task", "content": "valid task"},
				},
				"context": []any{
					map[string]any{
						"id":      "valid_task",
						"content": "context",
						"type":    string(plan.ContextTypeConstraint),
						"owners":  []any{"valid_task"},
					},
				},
			},
			errorContains: `ID "valid_task" is already used by a task item`,
		},
		{
			name: "task with duplicate dependencies",
			args: tools.Args{
				"tasks": []any{
					map[string]any{"id": "valid_task", "content": "valid task"},
					map[string]any{
						"id":           "child_task",
						"content":      "child task",
						"dependencies": []any{"valid_task", "valid_task"},
					},
				},
			},
			errorContains: "duplicate dependency IDs: valid_task",
		},
	})
}

func TestPlanAddRequiresItems(t *testing.T) {
	t.Parallel()

	manager := plan.NewManager(&bytes.Buffer{})
	tool := newAddTool(t, manager)

	_, err := tool.Run(context.Background(), tools.Args{})
	require.ErrorIs(t, err, tools.ErrArguments)
	require.ErrorContains(t, err, "nothing to add")
}

func TestPlanAddWithSameCallReferences(t *testing.T) {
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

	out, err := tool.Run(context.Background(), args)
	require.NoError(t, err)
	assert.Contains(t, out.Text, "Added 2 tasks and 1 context items")
	assert.Len(t, manager.AllItems(), 3)
}

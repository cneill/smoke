package planadd_test

import (
	"bytes"
	"context"
	"strings"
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

// namedManager creates an in-memory manager whose plan already has a name, which every plan write requires.
func namedManager(t *testing.T) *plan.Manager {
	t.Helper()

	manager := plan.NewManager(&bytes.Buffer{})
	name := "Test Plan"
	require.NoError(t, manager.UpdateMetadata(plan.MetadataUpdate{Name: &name}))

	return manager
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

			manager := namedManager(t)
			tool := newAddTool(t, manager)

			_, err := tool.Run(context.Background(), test.args)
			require.ErrorContains(t, err, test.errorContains)
			assert.Empty(t, manager.AllItems(), "failed call should not add any items")
		})
	}
}

func TestPlanAddMapsArgsToItems(t *testing.T) {
	t.Parallel()

	manager := namedManager(t)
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

func managerWithMetadata(t *testing.T, name, description string) *plan.Manager {
	t.Helper()

	manager := plan.NewManager(&bytes.Buffer{})
	update := plan.MetadataUpdate{}

	if name != "" {
		update.Name = &name
	}

	if description != "" {
		update.Description = &description
	}

	require.NoError(t, manager.UpdateMetadata(update))

	return manager
}

func TestPlanAddMetadata(t *testing.T) { //nolint:funlen
	t.Parallel()

	tests := []struct {
		name                string
		seedName            string
		seedDescription     string
		args                tools.Args
		expectedErr         string
		expectedName        string
		expectedDescription string
		expectedItemCount   int
		expectedOutput      string
	}{
		{
			name: "new plan named in the same call as its items",
			args: tools.Args{
				"metadata": map[string]any{
					"name":        "Migrate Authentication to JWT Tokens",
					"description": "Replace session cookies with signed JWTs.",
				},
				"tasks": []any{map[string]any{"id": "task1", "content": "do the thing"}},
			},
			expectedName:        "Migrate Authentication to JWT Tokens",
			expectedDescription: "Replace session cookies with signed JWTs.",
			expectedItemCount:   1,
			expectedOutput:      "Added 1 tasks and 0 context items; Updated plan metadata",
		},
		{
			name:        "unnamed plan rejected without metadata name",
			args:        tools.Args{"tasks": []any{map[string]any{"id": "task1", "content": "do the thing"}}},
			expectedErr: "plan name is required",
		},
		{
			name:        "unnamed plan rejected for metadata-only call without name",
			args:        tools.Args{"metadata": map[string]any{"description": "Only a description."}},
			expectedErr: "plan name is required",
		},
		{
			name:                "metadata-only call sets description",
			seedName:            "Existing Name",
			args:                tools.Args{"metadata": map[string]any{"description": "New description."}},
			expectedName:        "Existing Name",
			expectedDescription: "New description.",
			expectedOutput:      "Updated plan metadata",
		},
		{
			name:                "rename keeps existing description",
			seedName:            "Old Name",
			seedDescription:     "Old description.",
			args:                tools.Args{"metadata": map[string]any{"name": "New Name"}},
			expectedName:        "New Name",
			expectedDescription: "Old description.",
			expectedOutput:      "Updated plan metadata",
		},
		{
			name:                "empty description clears it",
			seedName:            "Existing Name",
			seedDescription:     "Old description.",
			args:                tools.Args{"metadata": map[string]any{"description": ""}},
			expectedName:        "Existing Name",
			expectedDescription: "",
			expectedOutput:      "Updated plan metadata",
		},
		{
			name:                "whitespace-only description clears it",
			seedName:            "Existing Name",
			seedDescription:     "Old description.",
			args:                tools.Args{"metadata": map[string]any{"description": " \n\t "}},
			expectedName:        "Existing Name",
			expectedDescription: "",
			expectedOutput:      "Updated plan metadata",
		},
		{
			name:         "clearing the name is rejected",
			seedName:     "Existing Name",
			args:         tools.Args{"metadata": map[string]any{"name": ""}},
			expectedErr:  "plan name is required",
			expectedName: "Existing Name",
		},
		{
			name:         "whitespace-only name is rejected",
			seedName:     "Existing Name",
			args:         tools.Args{"metadata": map[string]any{"name": "  \n "}},
			expectedErr:  "plan name is required",
			expectedName: "Existing Name",
		},
		{
			name:        "name over max length is rejected",
			args:        tools.Args{"metadata": map[string]any{"name": strings.Repeat("a", plan.MaxNameLength+1)}},
			expectedErr: "max is 64",
		},
		{
			name:         "description over max length is rejected",
			seedName:     "Existing Name",
			args:         tools.Args{"metadata": map[string]any{"description": strings.Repeat("d", plan.MaxDescriptionLength+1)}},
			expectedErr:  "max is 256",
			expectedName: "Existing Name",
		},
		{
			name:                "name and description are normalized",
			args:                tools.Args{"metadata": map[string]any{"name": "  Migrate\n\tAuth  ", "description": " Replace   cookies. "}},
			expectedName:        "Migrate Auth",
			expectedDescription: "Replace cookies.",
			expectedOutput:      "Updated plan metadata",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			manager := managerWithMetadata(t, test.seedName, test.seedDescription)
			tool := newAddTool(t, manager)

			out, err := tool.Run(context.Background(), test.args)
			if test.expectedErr != "" {
				require.ErrorIs(t, err, tools.ErrArguments)
				require.ErrorContains(t, err, test.expectedErr)
			} else {
				require.NoError(t, err)
				require.NotNil(t, out)
				assert.Contains(t, out.Text, test.expectedOutput)
			}

			metadata := manager.Metadata()
			assert.Equal(t, test.expectedName, metadata.Name)
			assert.Equal(t, test.expectedDescription, metadata.Description)
			assert.Len(t, manager.AllItems(), test.expectedItemCount)
		})
	}
}

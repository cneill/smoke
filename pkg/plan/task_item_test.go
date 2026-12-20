package plan_test

import (
	"testing"
	"time"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/stretchr/testify/require"
)

func TestTaskItem_OK(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		input         *plan.TaskItem
		errorContains string
	}{
		{
			name:          "nil",
			input:         nil,
			errorContains: "task item is empty",
		},
		{
			name:          "empty",
			input:         &plan.TaskItem{},
			errorContains: "missing base item properties",
		},
		{
			name: "mismatched item type",
			input: &plan.TaskItem{
				BaseItem: &plan.BaseItem{
					ID: "task1", Time: time.Now(), ItemType: plan.ItemTypeCompletion, Operation: plan.OperationAdd,
				},
			},
			errorContains: "mismatched item type",
		},
		{
			name:          "missing content",
			input:         &plan.TaskItem{BaseItem: plan.NewBaseItem(plan.ItemTypeTask, plan.OperationAdd)},
			errorContains: "missing content",
		},
		{
			name: "duplicate dependency IDs",
			input: plan.NewTaskItem("task1", "task content", plan.OperationAdd).
				SetDependencies("dep1", "dep2", "dep1"),
			errorContains: "duplicate dependency IDs: dep1",
		},
		{
			name:          "valid",
			input:         plan.NewTaskItem("task1", "task content", plan.OperationAdd),
			errorContains: "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			err := test.input.OK()

			if test.errorContains == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, test.errorContains)
			}
		})
	}
}

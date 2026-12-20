package plan_test

import (
	"testing"
	"time"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/stretchr/testify/require"
)

func TestContextItem_OK(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		input         *plan.ContextItem
		errorContains string
	}{
		{
			name:          "nil",
			input:         nil,
			errorContains: "context item is empty",
		},
		{
			name:          "empty",
			input:         &plan.ContextItem{},
			errorContains: "missing base item properties",
		},
		{
			name: "mismatched item type",
			input: &plan.ContextItem{
				BaseItem: &plan.BaseItem{
					ID: "task1", Time: time.Now(), ItemType: plan.ItemTypeTask, Operation: plan.OperationAdd,
				},
			},
			errorContains: "mismatched item type",
		},
		{
			name:          "unknown context type",
			input:         plan.NewContextItem("unknown", "context", plan.OperationAdd).SetOwners("task1"),
			errorContains: "unknown context type",
		},
		{
			name:          "missing content",
			input:         plan.NewContextItem(plan.ContextTypeCode, "", plan.OperationAdd).SetOwners("task1"),
			errorContains: "missing content",
		},
		{
			name:          "add without owners",
			input:         plan.NewContextItem(plan.ContextTypeCode, "context", plan.OperationAdd),
			errorContains: "missing owner IDs",
		},
		{
			name:          "update without owners is allowed",
			input:         plan.NewContextItem(plan.ContextTypeCode, "context", plan.OperationUpdate),
			errorContains: "",
		},
		{
			name: "duplicate owner IDs",
			input: plan.NewContextItem(plan.ContextTypeCode, "context", plan.OperationAdd).
				SetOwners("task1", "task2", "task1"),
			errorContains: "duplicate owner IDs: task1",
		},
		{
			name: "duplicate owner IDs on update",
			input: plan.NewContextItem(plan.ContextTypeCode, "context", plan.OperationUpdate).
				SetOwners("task1", "task1"),
			errorContains: "duplicate owner IDs: task1",
		},
		{
			name:          "valid",
			input:         plan.NewContextItem(plan.ContextTypeCode, "context", plan.OperationAdd).SetOwners("task1"),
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

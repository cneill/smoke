package plan

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManagerItemTimestamps(t *testing.T) {
	t.Parallel()

	added := time.Date(2026, time.December, 20, 1, 0, 0, 0, time.UTC)
	revisedAt := added.Add(time.Hour)

	tests := []struct {
		name          string
		id            string
		setup         func(t *testing.T, mgr *Manager)
		expectAdded   time.Time
		expectUpdated time.Time
		expectRevised bool
	}{
		{
			name:          "missing item",
			id:            "ghost",
			setup:         func(_ *testing.T, _ *Manager) {},
			expectAdded:   time.Time{},
			expectUpdated: time.Time{},
		},
		{
			name: "item added once",
			id:   "task1",
			setup: func(t *testing.T, mgr *Manager) {
				t.Helper()

				task := NewTaskItem("task1", "task", OperationAdd)
				task.Time = added
				require.NoError(t, mgr.AddItem(task.ToUnion()))
			},
			expectAdded:   added,
			expectUpdated: added,
		},
		{
			name: "revised item",
			id:   "task1",
			setup: func(t *testing.T, mgr *Manager) {
				t.Helper()

				task := NewTaskItem("task1", "task", OperationAdd)
				task.Time = added
				require.NoError(t, mgr.AddItem(task.ToUnion()))

				updated := NewTaskItem("task1", "task updated", OperationUpdate)
				updated.Time = revisedAt
				require.NoError(t, mgr.UpdateItem(updated.ToUnion()))
			},
			expectAdded:   added,
			expectUpdated: revisedAt,
			expectRevised: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			mgr := NewManager(&bytes.Buffer{})
			test.setup(t, mgr)

			gotAdded, gotUpdated, revised := mgr.itemTimestamps(test.id)

			assert.True(t, test.expectAdded.Equal(gotAdded), "expected added time %s, got %s", test.expectAdded, gotAdded)
			assert.True(t, test.expectUpdated.Equal(gotUpdated), "expected updated time %s, got %s", test.expectUpdated, gotUpdated)
			assert.Equal(t, test.expectRevised, revised, "unexpected revised flag")
		})
	}
}

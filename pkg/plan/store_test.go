package plan_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoreLazyManagerCreatesFilesOnFirstWrite(t *testing.T) {
	configDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configDir)

	store, err := plan.NewStore(t.TempDir())
	require.NoError(t, err)

	manager, metadata, err := store.NewLazyManager("main", "")
	require.NoError(t, err)

	assert.NoDirExists(t, metadata.BucketPath)
	assert.NoFileExists(t, metadata.LogPath)
	assert.NoFileExists(t, store.Bucket.FilePath(metadata.PlanID+".meta.json"))

	item := plan.NewTaskItem("task1", "do the thing", plan.OperationAdd).ToUnion()
	require.NoError(t, manager.HandleItem(item))

	assert.DirExists(t, metadata.BucketPath)
	assert.FileExists(t, metadata.LogPath)
	assert.FileExists(t, store.Bucket.FilePath(metadata.PlanID+".meta.json"))

	readMetadata, err := store.ReadMetadata(metadata.PlanID)
	require.NoError(t, err)
	assert.Equal(t, metadata.PlanID, readMetadata.PlanID)
	assert.Equal(t, metadata.LogPath, readMetadata.LogPath)
	assert.Equal(t, store.Bucket.ProjectPath, readMetadata.ProjectPath)
}

func TestStoreListAndOpenCurrentProjectPlans(t *testing.T) {
	configDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configDir)

	store, err := plan.NewStore(filepath.Join(t.TempDir(), "project"))
	require.NoError(t, err)

	oldManager, oldMetadata, err := store.NewLazyManager("main", "")
	require.NoError(t, err)
	require.NoError(t, oldManager.HandleItem(plan.NewTaskItem("old", "old plan", plan.OperationAdd).ToUnion()))

	oldMetadata.LastUsedAt = time.Now().Add(-time.Hour)
	require.NoError(t, store.WriteMetadata(oldMetadata))

	newManager, newMetadata, err := store.NewLazyManager("main", "")
	require.NoError(t, err)
	require.NoError(t, newManager.HandleItem(plan.NewTaskItem("new", "new plan", plan.OperationAdd).ToUnion()))

	newMetadata.LastUsedAt = time.Now()
	require.NoError(t, store.WriteMetadata(newMetadata))

	otherStore, err := plan.NewStore(filepath.Join(t.TempDir(), "other"))
	require.NoError(t, err)
	otherManager, _, err := otherStore.NewLazyManager("main", "")
	require.NoError(t, err)
	require.NoError(t, otherManager.HandleItem(plan.NewTaskItem("other", "other plan", plan.OperationAdd).ToUnion()))

	plans, err := store.List()
	require.NoError(t, err)
	require.Len(t, plans, 2)
	assert.Equal(t, newMetadata.PlanID, plans[0].PlanID)
	assert.Equal(t, oldMetadata.PlanID, plans[1].PlanID)

	opened, openedMetadata, err := store.Open(oldMetadata.PlanID)
	require.NoError(t, err)
	assert.Equal(t, oldMetadata.PlanID, openedMetadata.PlanID)
	assert.NotNil(t, opened.GetItemByID("old"))
	assert.Nil(t, opened.GetItemByID("new"))
}

func TestLazyManagerFromPathDoesNotCreateBeforeWrite(t *testing.T) {
	t.Parallel()

	metadata := plan.Metadata{LogPath: filepath.Join(t.TempDir(), "nested", "plan.jsonl")}

	manager, err := plan.LazyManagerFromMetadata(metadata)
	require.NoError(t, err)

	_, err = os.Stat(metadata.LogPath)
	assert.True(t, os.IsNotExist(err))

	require.Empty(t, manager.AllItems())
}

func TestStoreNewLazyManagerRespectsExplicitPlanID(t *testing.T) {
	tests := []struct {
		name           string
		explicitPlanID string
	}{
		{name: "uses_explicit_plan_id", explicitPlanID: "20261128T220000-main-deadbeef"},
		{name: "generates_plan_id_when_empty", explicitPlanID: ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())

			store, err := plan.NewStore(t.TempDir())
			require.NoError(t, err)

			_, metadata, err := store.NewLazyManager("main", test.explicitPlanID)
			require.NoError(t, err)

			if test.explicitPlanID != "" {
				assert.Equal(t, test.explicitPlanID, metadata.PlanID)
				assert.Equal(t, store.Bucket.FilePath(test.explicitPlanID+".jsonl"), metadata.LogPath)
			} else {
				assert.NotEmpty(t, metadata.PlanID)
			}
		})
	}
}

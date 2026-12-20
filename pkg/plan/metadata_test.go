package plan_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeMetadataText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "empty", input: "", expected: ""},
		{name: "whitespace only", input: " \t\n ", expected: ""},
		{name: "trimmed", input: "  hello world  ", expected: "hello world"},
		{name: "collapses internal runs", input: "hello\n\tworld   again", expected: "hello world again"},
		{name: "already normalized", input: "Hello World", expected: "Hello World"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.expected, plan.NormalizeMetadataText(test.input))
		})
	}
}

func TestMetadataOK(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		metadata    plan.Metadata
		expectedErr string
	}{
		{
			name:        "empty name rejected",
			metadata:    plan.Metadata{},
			expectedErr: "plan name is required",
		},
		{
			name:     "name only",
			metadata: plan.Metadata{Name: "Do The Thing"},
		},
		{
			name:     "name with description",
			metadata: plan.Metadata{Name: "Do The Thing", Description: "Details here."},
		},
		{
			name:     "name at max length",
			metadata: plan.Metadata{Name: strings.Repeat("a", plan.MaxNameLength)},
		},
		{
			name:        "name over max length",
			metadata:    plan.Metadata{Name: strings.Repeat("a", plan.MaxNameLength+1)},
			expectedErr: "plan name is 65 characters, max is 64",
		},
		{
			name:     "rune limits not byte limits",
			metadata: plan.Metadata{Name: strings.Repeat("é", plan.MaxNameLength)},
		},
		{
			name:        "rune limit exceeded with multibyte",
			metadata:    plan.Metadata{Name: strings.Repeat("é", plan.MaxNameLength+1)},
			expectedErr: "plan name is 65 characters, max is 64",
		},
		{
			name:     "description at max length",
			metadata: plan.Metadata{Name: "Name", Description: strings.Repeat("d", plan.MaxDescriptionLength)},
		},
		{
			name:        "description over max length",
			metadata:    plan.Metadata{Name: "Name", Description: strings.Repeat("d", plan.MaxDescriptionLength+1)},
			expectedErr: "plan description is 257 characters, max is 256",
		},
		{
			name:        "description rune limit exceeded with multibyte",
			metadata:    plan.Metadata{Name: "Name", Description: strings.Repeat("é", plan.MaxDescriptionLength+1)},
			expectedErr: "plan description is 257 characters, max is 256",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			original := test.metadata

			err := test.metadata.OK()
			if test.expectedErr == "" {
				require.NoError(t, err)

				return
			}

			require.ErrorContains(t, err, test.expectedErr)
			assert.Equal(t, original, test.metadata, "OK must not mutate the metadata")
		})
	}
}

func TestMetadataWithUpdate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		metadata plan.Metadata
		update   plan.MetadataUpdate
		expected plan.Metadata
	}{
		{
			name:     "zero update leaves metadata unchanged",
			metadata: plan.Metadata{Name: "Current Name", Description: "Current description."},
			expected: plan.Metadata{Name: "Current Name", Description: "Current description."},
		},
		{
			name:     "sets name and description",
			metadata: plan.Metadata{},
			update:   plan.MetadataUpdate{Name: new("New Name"), Description: new("New description.")},
			expected: plan.Metadata{Name: "New Name", Description: "New description."},
		},
		{
			name:     "omitted description keeps existing",
			metadata: plan.Metadata{Name: "Current Name", Description: "Current description."},
			update:   plan.MetadataUpdate{Name: new("Renamed")},
			expected: plan.Metadata{Name: "Renamed", Description: "Current description."},
		},
		{
			name:     "empty description clears it",
			metadata: plan.Metadata{Name: "Current Name", Description: "Current description."},
			update:   plan.MetadataUpdate{Description: new("")},
			expected: plan.Metadata{Name: "Current Name", Description: ""},
		},
		{
			name:     "whitespace-only description is cleared",
			metadata: plan.Metadata{Name: "Current Name", Description: "Current description."},
			update:   plan.MetadataUpdate{Description: new("   \n\t ")},
			expected: plan.Metadata{Name: "Current Name", Description: ""},
		},
		{
			name:     "normalizes name and description",
			metadata: plan.Metadata{},
			update:   plan.MetadataUpdate{Name: new("  New\nName "), Description: new(" a\t b ")},
			expected: plan.Metadata{Name: "New Name", Description: "a b"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.expected, test.metadata.WithUpdate(test.update))
		})
	}
}

func TestManagerUpdateMetadata(t *testing.T) {
	t.Parallel()

	t.Run("zero update is a no-op", func(t *testing.T) {
		t.Parallel()

		mgr := plan.NewManager(&bytes.Buffer{})
		require.NoError(t, mgr.UpdateMetadata(plan.MetadataUpdate{}))
		assert.Empty(t, mgr.Metadata().Name)
	})

	t.Run("in-memory manager update without log path", func(t *testing.T) {
		t.Parallel()

		mgr := plan.NewManager(&bytes.Buffer{})
		require.NoError(t, mgr.UpdateMetadata(plan.MetadataUpdate{
			Name:        new("  Named Plan "),
			Description: new(" Does\nthings. "),
		}))

		metadata := mgr.Metadata()
		assert.Equal(t, "Named Plan", metadata.Name)
		assert.Equal(t, "Does things.", metadata.Description)
		assert.Empty(t, metadata.LogPath)
	})

	t.Run("unnamed plan requires a name to validate", func(t *testing.T) {
		t.Parallel()

		mgr := plan.NewManager(&bytes.Buffer{})

		require.ErrorContains(t, mgr.ValidateMetadata(plan.MetadataUpdate{}), "plan name is required")
		require.ErrorContains(t, mgr.ValidateMetadata(plan.MetadataUpdate{Description: new("d")}), "plan name is required")
		require.NoError(t, mgr.ValidateMetadata(plan.MetadataUpdate{Name: new("Name")}))
	})

	t.Run("rejects empty name", func(t *testing.T) {
		t.Parallel()

		mgr := plan.NewManager(&bytes.Buffer{})
		require.NoError(t, mgr.UpdateMetadata(plan.MetadataUpdate{Name: new("Name")}))

		err := mgr.UpdateMetadata(plan.MetadataUpdate{Name: new("  ")})
		require.ErrorContains(t, err, "plan name is required")
		assert.Equal(t, "Name", mgr.Metadata().Name)
	})

	t.Run("rejects overlong name", func(t *testing.T) {
		t.Parallel()

		mgr := plan.NewManager(&bytes.Buffer{})
		err := mgr.UpdateMetadata(plan.MetadataUpdate{Name: new(strings.Repeat("a", plan.MaxNameLength+1))})
		require.ErrorContains(t, err, "plan name is 65 characters, max is 64")
		assert.Empty(t, mgr.Metadata().Name)
	})

	t.Run("metadata returns copies", func(t *testing.T) {
		t.Parallel()

		mgr := plan.NewManager(&bytes.Buffer{})
		require.NoError(t, mgr.UpdateMetadata(plan.MetadataUpdate{Name: new("Name")}))

		metadata := mgr.Metadata()
		metadata.Name = "mutated"
		assert.Equal(t, "Name", mgr.Metadata().Name)
	})
}

func TestManagerUpdateMetadataPersists(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	store, err := plan.NewStore(t.TempDir())
	require.NoError(t, err)

	mgr, metadata, err := store.NewLazyManager("main", "")
	require.NoError(t, err)

	metaPath := store.Bucket.FilePath(metadata.PlanID + ".meta.json")

	require.NoError(t, mgr.UpdateMetadata(plan.MetadataUpdate{
		Name:        new("Migrate Authentication"),
		Description: new("Replace cookies with JWTs."),
	}))
	require.FileExists(t, metaPath)

	// the plan log and metadata are also written when the first item is added
	require.NoError(t, mgr.ApplyItems([]*plan.ItemUnion{
		plan.NewTaskItem("task1", "do the thing", plan.OperationAdd).ToUnion(),
	}))
	require.FileExists(t, metadata.LogPath)

	readMetadata, err := store.ReadMetadata(metadata.PlanID)
	require.NoError(t, err)
	assert.Equal(t, "Migrate Authentication", readMetadata.Name)
	assert.Equal(t, "Replace cookies with JWTs.", readMetadata.Description)

	// reopened managers and loaded metadata (which has no metadata path cached) can still update metadata
	oldLastUsed := time.Now().UTC().Add(-time.Hour)
	readMetadata.LastUsedAt = oldLastUsed
	require.NoError(t, store.WriteMetadata(readMetadata))

	reopened, openedMetadata, err := store.Open(metadata.PlanID)
	require.NoError(t, err)
	assert.Equal(t, "Migrate Authentication", reopened.Metadata().Name)
	assert.Equal(t, openedMetadata.LastUsedAt, reopened.Metadata().LastUsedAt)
	assert.True(t, reopened.Metadata().LastUsedAt.After(oldLastUsed))

	require.NoError(t, reopened.UpdateMetadata(plan.MetadataUpdate{Description: new("")}))

	readMetadata, err = store.ReadMetadata(metadata.PlanID)
	require.NoError(t, err)
	assert.Equal(t, "Migrate Authentication", readMetadata.Name)
	assert.Empty(t, readMetadata.Description)
	assert.Equal(t, openedMetadata.LastUsedAt, readMetadata.LastUsedAt)
}

func TestMetadataFilePath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		metadata plan.Metadata
		expected string
	}{
		{
			name:     "joined to log path dir",
			metadata: plan.Metadata{PlanID: "plan1", LogPath: "/plans/bucket/plan1.jsonl"},
			expected: "/plans/bucket/plan1.meta.json",
		},
		{
			name:     "empty log path",
			metadata: plan.Metadata{PlanID: "plan1"},
			expected: "plan1.meta.json",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.expected, test.metadata.FilePath())
		})
	}
}

func TestMetadataDisplayName(t *testing.T) {
	t.Parallel()

	ts := time.Date(2026, 12, 20, 18, 30, 0, 0, time.UTC)
	metadata := plan.Metadata{PlanID: "plan1", SessionName: "main", LastUsedAt: ts}
	localTS := ts.Local().Format(time.DateTime) //nolint:gosmopolitan

	assert.Equal(t, "plan1 (main, "+localTS+")", metadata.DisplayName())
	assert.Equal(t, "plan1, main, "+localTS, metadata.Details())

	metadata.Name = "Named Plan"
	assert.Equal(t, "Named Plan", metadata.DisplayName())
}

package edit_test

import (
	iofs "io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/cneill/smoke/pkg/fs"
	"github.com/cneill/smoke/pkg/tools"
	"github.com/cneill/smoke/pkg/tools/handlers/edit"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEditToolRun(t *testing.T) { //nolint:funlen
	t.Parallel()

	tempDir := t.TempDir()
	tool := &edit.Edit{ProjectPath: tempDir}

	tests := []struct {
		name            string
		skipInit        bool
		initContent     string
		initMode        iofs.FileMode
		args            tools.Args
		expectNoFile    bool
		expectedContent string
		expectedMode    iofs.FileMode
		expectedOutput  string
		errorIs         []error
		errorContains   string
	}{
		{
			name:            "missing_path",
			initContent:     "alpha beta gamma",
			args:            tools.Args{},
			expectedContent: "alpha beta gamma",
			errorIs:         []error{tools.ErrArguments},
		},
		{
			name:         "insecure_path",
			skipInit:     true,
			expectNoFile: true,
			args: tools.Args{
				edit.ParamPath:  "../outside.txt",
				edit.ParamEdits: []any{map[string]any{edit.ParamOldText: "alpha", edit.ParamNewText: "beta"}},
			},
			errorIs: []error{tools.ErrArguments, fs.ErrInsecureTargetPath},
		},
		{
			name:        "missing_edits",
			initContent: "alpha beta gamma",
			args: tools.Args{
				edit.ParamPath: "missing_edits_test.txt",
			},
			expectedContent: "alpha beta gamma",
			errorIs:         []error{tools.ErrArguments},
		},
		{
			name:        "successful_multi_edit_merge",
			initContent: "alpha middle gamma tail",
			initMode:    0o600,
			args: tools.Args{
				edit.ParamPath: "successful_multi_edit_merge_test.txt",
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "alpha", edit.ParamNewText: "beta"},
					map[string]any{edit.ParamOldText: "gamma", edit.ParamNewText: "delta"},
				},
			},
			expectedContent: "beta middle delta tail",
			expectedMode:    0o600,
			expectedOutput:  "Applied 2 edit(s) to \"successful_multi_edit_merge_test.txt\"",
		},
		{
			name:        "missing_match_errors",
			initContent: "alpha middle gamma tail",
			args: tools.Args{
				edit.ParamPath: "missing_match_errors_test.txt",
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "omega", edit.ParamNewText: "delta"},
				},
			},
			expectedContent: "alpha middle gamma tail",
			errorIs:         []error{tools.ErrArguments},
			errorContains:   "not found",
		},
		{
			name:        "duplicate_match_errors",
			initContent: "alpha twice gamma",
			args: tools.Args{
				edit.ParamPath: "duplicate_match_errors_test.txt",
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "a", edit.ParamNewText: "beta"},
				},
			},
			expectedContent: "alpha twice gamma",
			errorIs:         []error{tools.ErrArguments},
			errorContains:   "edits[0]: multiple matches (lines 1, 1, 1, 1)",
		},
		{
			name:        "overlapping_duplicate_match_errors",
			initContent: "ababa tail",
			args: tools.Args{
				edit.ParamPath: "overlapping_duplicate_match_errors_test.txt",
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "aba", edit.ParamNewText: "xyz"},
				},
			},
			expectedContent: "ababa tail",
			errorIs:         []error{tools.ErrArguments},
			errorContains:   "edits[0]: multiple matches (lines 1, 1)",
		},
		{
			name:        "multiline_duplicate_matches",
			initContent: "abc\nabc\nabc\nabc\nzyx\nabc\nabc", //nolint:dupword
			args: tools.Args{
				edit.ParamPath: "multiline_duplicate_matches_test.txt",
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "abc\n", edit.ParamNewText: "xyz"},
				},
			},
			expectedContent: "abc\nabc\nabc\nabc\nzyx\nabc\nabc", //nolint:dupword
			errorIs:         []error{tools.ErrArguments},
			errorContains:   "edits[0]: multiple matches (lines 1, 2, 3, 4, 6)",
		},
		{
			name:        "adjacent_edits_succeed",
			initContent: "abcdef",
			args: tools.Args{
				edit.ParamPath: "adjacent_edits_succeed_test.txt",
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "abc", edit.ParamNewText: "123"},
					map[string]any{edit.ParamOldText: "def", edit.ParamNewText: "456"},
				},
			},
			expectedContent: "123456",
		},
		{
			name:        "empty_new_text_deletes_match",
			initContent: "alpha beta gamma",
			args: tools.Args{
				edit.ParamPath: "empty_new_text_deletes_match_test.txt",
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: " beta", edit.ParamNewText: ""},
				},
			},
			expectedContent: "alpha gamma",
		},
		{
			name:        "matches_are_based_on_original_contents",
			initContent: "alpha gamma",
			args: tools.Args{
				edit.ParamPath: "matches_are_based_on_original_contents_test.txt",
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "alpha", edit.ParamNewText: "gamma"},
					map[string]any{edit.ParamOldText: "gamma", edit.ParamNewText: "delta"},
				},
			},
			expectedContent: "gamma delta",
		},
		{
			name:        "empty_old_text_errors",
			initContent: "alpha gamma",
			args: tools.Args{
				edit.ParamPath: "empty_old_text_errors_test.txt",
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "", edit.ParamNewText: "delta"},
				},
			},
			expectedContent: "alpha gamma",
			errorIs:         []error{tools.ErrArguments},
			errorContains:   "must not be empty",
		},
		{
			name:        "duplicate_edits_same_span_error",
			initContent: "alpha gamma",
			args: tools.Args{
				edit.ParamPath: "duplicate_edits_same_span_error_test.txt",
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "alpha", edit.ParamNewText: "beta"},
					map[string]any{edit.ParamOldText: "alpha", edit.ParamNewText: "omega"},
				},
			},
			expectedContent: "alpha gamma",
			errorIs:         []error{tools.ErrArguments},
			errorContains:   "overlaps",
		},
		{
			name:        "missing_new_text_errors",
			initContent: "alpha gamma",
			args: tools.Args{
				edit.ParamPath: "missing_new_text_errors_test.txt",
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "alpha"},
				},
			},
			expectedContent: "alpha gamma",
			errorIs:         []error{tools.ErrArguments},
			errorContains:   "missing \"old_text\" or \"new_text\"",
		},
		{
			name:        "overlapping_edits_error",
			initContent: "abcdef",
			args: tools.Args{
				edit.ParamPath: "overlapping_edits_error_test.txt",
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "abcd", edit.ParamNewText: "wxyz"},
					map[string]any{edit.ParamOldText: "cde", edit.ParamNewText: "123"},
				},
			},
			expectedContent: "abcdef",
			errorIs:         []error{tools.ErrArguments},
			errorContains:   "overlaps",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			fileName := test.name + "_test.txt"
			if path, ok := test.args[edit.ParamPath].(string); ok {
				fileName = path
			}

			tempPath := filepath.Join(tempDir, fileName)

			if !test.skipInit {
				mode := test.initMode
				if mode == 0 {
					mode = 0o644
				}

				require.NoError(t, os.WriteFile(tempPath, []byte(test.initContent), mode))
			}

			output, runErr := tool.Run(t.Context(), test.args)
			assertEditRunOutput(t, output, runErr, test.expectedOutput, test.errorIs, test.errorContains)
			assertEditFileState(t, tempPath, test.expectNoFile, test.expectedContent, test.expectedMode)
		})
	}
}

func TestEditToolRunCreate(t *testing.T) { //nolint:funlen
	t.Parallel()

	tempDir := t.TempDir()
	tool := &edit.Edit{ProjectPath: tempDir}

	tests := []struct {
		name            string
		existingContent *string
		args            tools.Args
		expectNoFile    bool
		expectedContent string
		expectedMode    iofs.FileMode
		expectedOutput  string
		errorIs         []error
		errorContains   string
	}{
		{
			name: "create_new_file",
			args: tools.Args{
				edit.ParamPath:   "create_new_file_test.txt",
				edit.ParamCreate: true,
				edit.ParamEdits: []any{
					map[string]any{edit.ParamNewText: "hello world"},
				},
			},
			expectedContent: "hello world",
			expectedMode:    0o644,
			expectedOutput:  "Wrote contents to \"create_new_file_test.txt\"",
		},
		{
			name: "create_new_file_ignores_old_text",
			args: tools.Args{
				edit.ParamPath:   "create_new_file_ignores_old_text_test.txt",
				edit.ParamCreate: true,
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "ignored", edit.ParamNewText: "hello"},
				},
			},
			expectedContent: "hello",
			expectedMode:    0o644,
		},
		{
			name: "create_empty_file",
			args: tools.Args{
				edit.ParamPath:   "create_empty_file_test.txt",
				edit.ParamCreate: true,
				edit.ParamEdits: []any{
					map[string]any{edit.ParamNewText: ""},
				},
			},
			expectedContent: "",
			expectedMode:    0o644,
		},
		{
			name:            "create_existing_file_errors",
			existingContent: new("existing"),
			args: tools.Args{
				edit.ParamPath:   "create_existing_file_errors_test.txt",
				edit.ParamCreate: true,
				edit.ParamEdits: []any{
					map[string]any{edit.ParamNewText: "new"},
				},
			},
			expectedContent: "existing",
			errorIs:         []error{tools.ErrFileSystem},
			errorContains:   "refusing to overwrite",
		},
		{
			name:         "create_multiple_edits_errors",
			expectNoFile: true,
			args: tools.Args{
				edit.ParamPath:   "create_multiple_edits_errors_test.txt",
				edit.ParamCreate: true,
				edit.ParamEdits: []any{
					map[string]any{edit.ParamNewText: "one"},
					map[string]any{edit.ParamNewText: "two"},
				},
			},
			errorIs:       []error{tools.ErrArguments},
			errorContains: "exactly 1 edit allowed",
		},
		{
			name:         "create_missing_new_text_errors",
			expectNoFile: true,
			args: tools.Args{
				edit.ParamPath:   "create_missing_new_text_errors_test.txt",
				edit.ParamCreate: true,
				edit.ParamEdits: []any{
					map[string]any{edit.ParamOldText: "unused"},
				},
			},
			errorIs:       []error{tools.ErrArguments},
			errorContains: "missing \"new_text\"",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			fileName, ok := test.args[edit.ParamPath].(string)
			require.True(t, ok)

			tempPath := filepath.Join(tempDir, fileName)
			if test.existingContent != nil {
				require.NoError(t, os.WriteFile(tempPath, []byte(*test.existingContent), 0o644))
			}

			output, runErr := tool.Run(t.Context(), test.args)
			assertEditRunOutput(t, output, runErr, test.expectedOutput, test.errorIs, test.errorContains)
			assertEditFileState(t, tempPath, test.expectNoFile, test.expectedContent, test.expectedMode)
		})
	}
}

func assertEditRunOutput(t *testing.T, output *tools.Output, runErr error, expectedOutput string, errorIs []error, errorContains string) {
	t.Helper()

	if len(errorIs) == 0 {
		require.NoError(t, runErr)

		if expectedOutput != "" {
			require.NotNil(t, output)
			assert.Equal(t, expectedOutput, output.Text)
		}

		return
	}

	for _, expectedErr := range errorIs {
		require.ErrorIs(t, runErr, expectedErr)
	}

	if errorContains != "" {
		require.ErrorContains(t, runErr, errorContains)
	}
}

func assertEditFileState(t *testing.T, path string, expectNoFile bool, expectedContent string, expectedMode iofs.FileMode) {
	t.Helper()

	if expectNoFile {
		_, err := os.Stat(path)
		assert.ErrorIs(t, err, iofs.ErrNotExist)

		return
	}

	result, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, expectedContent, string(result))

	if expectedMode != 0 {
		stat, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, expectedMode, stat.Mode().Perm())
	}
}

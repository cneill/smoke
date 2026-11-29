package fs

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

func AtomicWrite(absPath string, contents []byte, mode os.FileMode) error { //nolint:cyclop
	if !filepath.IsAbs(absPath) {
		return fmt.Errorf("must supply absolute path")
	}

	closed := false
	renamed := false
	destDir := filepath.Dir(absPath)

	temp, err := os.CreateTemp(destDir, ".smoke_*.tmp")
	if err != nil {
		return fmt.Errorf("failed to create temporary file: %w", err)
	}

	defer func() {
		if !closed {
			if err := temp.Close(); err != nil {
				slog.Error("failed to close temporary file", "path", temp.Name(), "error", err)
			}
		}

		if !renamed {
			if err := os.Remove(temp.Name()); err != nil {
				slog.Error("failed to clean up temporary file", "path", temp.Name(), "error", err)
			}
		}
	}()

	if _, err := temp.Write(contents); err != nil {
		return fmt.Errorf("failed to write contents to temporary file %q: %w", temp.Name(), err)
	}

	if err := temp.Sync(); err != nil {
		return fmt.Errorf("failed to sync contents to temporary file %q: %w", temp.Name(), err)
	}

	if err := temp.Chmod(mode); err != nil {
		return fmt.Errorf("failed to chmod temporary file %q: %w", temp.Name(), err)
	}

	err = temp.Close()
	closed = true // don't close twice no matter what

	if err != nil {
		return fmt.Errorf("failed to close temporary file %q: %w", temp.Name(), err)
	}

	if err := os.Rename(temp.Name(), absPath); err != nil {
		return fmt.Errorf("failed to move %q to %q: %w", temp.Name(), absPath, err)
	}

	renamed = true

	destDirFile, err := os.Open(destDir)
	if err != nil {
		return fmt.Errorf("failed to open destination dir %q to sync: %w", destDir, err)
	}

	syncErr := destDirFile.Sync()
	closeErr := destDirFile.Close()

	if syncErr != nil {
		return fmt.Errorf("failed to sync destination dir %q to disk: %w", destDir, syncErr)
	}

	if closeErr != nil {
		return fmt.Errorf("failed to close destination dir %q after sync: %w", destDir, closeErr)
	}

	return nil
}

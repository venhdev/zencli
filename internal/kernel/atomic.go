package kernel

import (
	"fmt"
	"os"
	"path/filepath"
)

// writeAtomicFile writes to a temporary file in the target directory, applies mode,
// closes it, and atomically renames it to destPath.
func writeAtomicFile(destPath string, mode os.FileMode, write func(*os.File) error) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".zencli-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := write(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if mode != 0 {
		if err := tmp.Chmod(mode); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return fmt.Errorf("replace %s: %w", destPath, err)
	}
	cleanup = false
	return nil
}

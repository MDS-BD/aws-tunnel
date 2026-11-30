package cache

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func writeCacheFile(path string, data []byte) error {
	// Write beside the destination so replacement stays on the same volume.
	// Windows permissions inherit the user cache directory's ACL, not Unix modes.
	f, err := os.CreateTemp(filepath.Dir(path), ".aws-tunnel-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(f.Name())
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	// Never delete the live cache first: a failed replacement must leave it intact.
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

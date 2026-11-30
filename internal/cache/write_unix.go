//go:build !windows

package cache

import "github.com/google/renameio/v2"

func writeCacheFile(path string, data []byte) error {
	return renameio.WriteFile(path, data, 0o600)
}

//go:build unix

package history

import (
	"fmt"
	"golang.org/x/sys/unix"
	"path/filepath"
)

func reserveDisk(path string) error {
	var stat unix.Statfs_t
	if e := unix.Statfs(filepath.Dir(path), &stat); e != nil {
		return e
	}
	if uint64(stat.Bavail)*uint64(stat.Bsize) < MaintenanceReserveBytes {
		return fmt.Errorf("%w: less than 4 MiB free maintenance reserve", ErrStorageFull)
	}
	return nil
}

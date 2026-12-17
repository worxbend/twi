//go:build unix

package sqlite

import (
	"fmt"
	"math/bits"
	"path/filepath"

	"github.com/worxbend/twi/internal/history"
	"golang.org/x/sys/unix"
)

func reserveDisk(path string) error {
	var stat unix.Statfs_t
	if err := unix.Statfs(filepath.Dir(path), &stat); err != nil {
		return err
	}
	return checkFreeDisk(stat.Bavail, stat.Bsize)
}

func checkFreeDisk[A, B ~int | ~int32 | ~int64 | ~uint | ~uint32 | ~uint64](bavail A, bsize B) error {
	if bavail <= 0 || bsize <= 0 {
		return fmt.Errorf("%w: less than 4 MiB free maintenance reserve", history.ErrStorageFull)
	}
	hi, lo := bits.Mul64(uint64(bavail), uint64(bsize))
	if hi == 0 && lo < history.MaintenanceReserveBytes {
		return fmt.Errorf("%w: less than 4 MiB free maintenance reserve", history.ErrStorageFull)
	}
	return nil
}

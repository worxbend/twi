//go:build unix

package doctor

import "golang.org/x/sys/unix"

// checkDirWritable asks the kernel whether this process may create files in
// dir, without creating one. Creating an entry needs search (X) as well as
// write (W) permission on the directory. access(2) also reports a read-only
// filesystem (EROFS).
func checkDirWritable(dir string) error {
	return unix.Access(dir, unix.W_OK|unix.X_OK)
}

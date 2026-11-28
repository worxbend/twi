package privatefs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// maxSymlinkHops bounds the symlinks one CheckAncestry walk follows, like the
// kernel's MAXSYMLINKS.
const maxSymlinkHops = 40

// CheckAncestry walks from path up to the root, so no other user can redirect
// path by changing a directory entry above it (DATA-035, ADR 0013):
//
//   - every component must be a directory or a symlink;
//   - every directory that holds a component must be owned by the effective
//     user or root, and must not be other-writable unless it is sticky;
//   - a symlink must be owned by the user or root, and its target must not
//     use ".." after a directory name. The target is walked by the same
//     rules, so a chain cannot pass through an untrusted link.
//
// Group write is allowed (user private group layouts with umask 0002). The
// leaf itself is not judged as a holder, and must still not be a symlink:
// CheckDir applies CheckAncestry when CheckAncestors is set, then
// CheckDirInfo.
func (p Policy) CheckAncestry(path string) error {
	path, err := p.absolutePath(path)
	if err != nil {
		return err
	}
	hops := 0
	return p.walkAncestry(path, false, &hops)
}

// absolutePath returns path in the form the walk judges. A relative path is
// joined onto the real (symlink-resolved) working directory, which is where
// the kernel resolves it, so the walk reaches the working directory's
// ancestors; raw $PWD may name symlinks the kernel never passes. A ".."
// after a directory name is rejected, as in a symlink target: cleaning would
// skip that name.
func (p Policy) absolutePath(path string) (string, error) {
	if climbsAfterName(path) {
		return "", p.violation("%s directory path uses .. after a directory name: %s", p.Label, path)
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", err
	}
	return filepath.Join(real, path), nil
}

// CheckCreatable walks the deepest existing ancestor of a missing path with
// CheckAncestry, judging that ancestor as a holder too, so a caller never
// creates directories below an unsafe one. An existing path passes: the
// caller judges it as it is.
func (p Policy) CheckCreatable(path string) error {
	path, err := p.absolutePath(path)
	if err != nil {
		return err
	}
	existing := path
	for {
		_, err := os.Lstat(existing)
		if err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if !errors.Is(err, fs.ErrNotExist) || parent == existing {
			return err
		}
		existing = parent
	}
	if existing == path {
		return nil
	}
	hops := 0
	return p.walkAncestry(existing, true, &hops)
}

// checkCreatable applies CheckCreatable when the policy checks ancestors.
func (p Policy) checkCreatable(path string) error {
	if !p.CheckAncestors {
		return nil
	}
	return p.CheckCreatable(path)
}

// walkAncestry judges path and every component above it. holdsFirst says
// whether path itself holds a component of the checked path: a symlink
// target and the base of a directory to create do, the checked leaf does not.
func (p Policy) walkAncestry(path string, holdsFirst bool, hops *int) error {
	for dir, holds := path, holdsFirst; ; dir, holds = filepath.Dir(dir), true {
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			err = p.followSymlink(dir, info, hops)
		case !info.IsDir():
			err = p.violation("%s directory path has a non-directory component: %s", p.Label, dir)
		case holds:
			err = p.checkHolder(dir, info)
		}
		if err != nil {
			return err
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// checkHolder rejects a directory, described by info, in which another user
// could rename, replace or delete an entry: one owned by someone other than
// the user or root, or other-writable without the sticky bit. A sticky
// directory protects only entries the user or root owns; the walk judges
// the entry itself next (as a holder or a symlink), and the leaf's owner is
// judged by CheckDirInfo.
func (p Policy) checkHolder(dir string, info fs.FileInfo) error {
	swappable := info.Mode().Perm()&0o002 != 0 && info.Mode()&fs.ModeSticky == 0
	if !ownedByUserOrRoot(info) || swappable {
		return p.violation("%s directory path passes through a directory another user could change: %s", p.Label, dir)
	}
	return nil
}

// followSymlink rejects link, described by info, unless the user or root owns
// it, then walks its target. The directory holding link is judged by the
// walk that reached link.
func (p Policy) followSymlink(link string, info fs.FileInfo, hops *int) error {
	*hops++
	if *hops > maxSymlinkHops {
		return p.violation("%s directory path has too many symlinks: %s", p.Label, link)
	}
	if !ownedByUserOrRoot(info) {
		return p.violation("%s directory path must not contain a symlink another user could change: %s", p.Label, link)
	}
	target, err := os.Readlink(link)
	if err != nil {
		return err
	}
	if climbsAfterName(target) {
		return p.violation("%s directory path has a symlink whose target uses .. after a directory name: %s", p.Label, link)
	}
	if target, err = absoluteTarget(link, target); err != nil {
		return err
	}
	return p.walkAncestry(target, true, hops)
}

// climbsAfterName reports whether target has a ".." element after a
// directory name (or, for an absolute target, anywhere). filepath.Join and
// filepath.Dir would clean "name/.." away without the walk ever judging
// name, although the kernel resolves name, maybe through an untrusted
// symlink. A leading run of ".." in a relative target is safe: it climbs
// from the real directory that holds the link (absoluteTarget).
func climbsAfterName(target string) bool {
	named := filepath.IsAbs(target)
	for _, elem := range strings.Split(target, string(filepath.Separator)) {
		switch elem {
		case "", ".":
		case "..":
			if named {
				return true
			}
		default:
			named = true
		}
	}
	return false
}

// absoluteTarget returns link's target as an absolute path. A relative target
// is resolved against the real directory that holds link, as the kernel
// resolves it.
func absoluteTarget(link, target string) (string, error) {
	if filepath.IsAbs(target) {
		return target, nil
	}
	holder, err := filepath.EvalSymlinks(filepath.Dir(link))
	if err != nil {
		return "", err
	}
	return filepath.Join(holder, target), nil
}

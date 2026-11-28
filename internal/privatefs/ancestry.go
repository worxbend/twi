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

// CheckAncestry walks from path up to the root and rejects a component that
// is not a directory or is an untrusted symlink. A symlink is trusted when
// only the effective user or root could have placed or changed it: one of
// them owns the link and the directory that holds it, and that directory is
// not group- or other-writable. A trusted symlink's target is walked by the
// same rule, so a chain cannot pass through an untrusted link (DATA-035,
// ADR 0013). The leaf itself must still not be a symlink: CheckDir applies
// CheckAncestry when CheckAncestors is set, then CheckDirInfo.
func (p Policy) CheckAncestry(path string) error {
	hops := 0
	return p.walkAncestry(path, &hops)
}

// CheckCreatable applies CheckAncestry to the deepest existing ancestor of a
// missing path, so a caller never creates directories below an unsafe one.
// An existing path passes: the caller judges it as it is.
func (p Policy) CheckCreatable(path string) error {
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
	return p.CheckAncestry(existing)
}

// checkCreatable applies CheckCreatable when the policy checks ancestors.
func (p Policy) checkCreatable(path string) error {
	if !p.CheckAncestors {
		return nil
	}
	return p.CheckCreatable(path)
}

func (p Policy) walkAncestry(path string, hops *int) error {
	for dir := path; ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if err := p.followSymlink(dir, info, hops); err != nil {
				return err
			}
		} else if !info.IsDir() {
			return p.violation("%s directory path has a non-directory component: %s", p.Label, dir)
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// followSymlink rejects link, described by info, unless it is trusted, then
// walks its target.
func (p Policy) followSymlink(link string, info fs.FileInfo, hops *int) error {
	*hops++
	if *hops > maxSymlinkHops {
		return p.violation("%s directory path has too many symlinks: %s", p.Label, link)
	}
	holder, err := os.Stat(filepath.Dir(link))
	if err != nil {
		return err
	}
	if !ownedByUserOrRoot(info) || !ownedByUserOrRoot(holder) || holder.Mode().Perm()&0o022 != 0 {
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
	return p.walkAncestry(target, hops)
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

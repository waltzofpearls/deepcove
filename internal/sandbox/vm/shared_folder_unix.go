//go:build linux || darwin

package vm

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// openFolderWithoutLinks opens path one folder at a time from the root, and refuses a link at any step.
// Each step starts from a folder already open, so nothing can redirect it partway.
func openFolderWithoutLinks(path string) (*os.File, error) {
	current, err := unix.Open("/", openFolderFlags, 0)
	if err != nil {
		return nil, err
	}
	for _, name := range strings.Split(strings.Trim(path, "/"), "/") {
		if name == "" {
			continue
		}
		next, err := unix.Openat(current, name, openFolderFlags|unix.O_NOFOLLOW, 0)
		_ = unix.Close(current)
		if err != nil {
			return nil, err
		}
		current = next
	}
	return os.NewFile(uintptr(current), path), nil
}

func openParentFolder(fd int) (int, error) {
	return unix.Openat(fd, "..", openFolderFlags|unix.O_NOFOLLOW, 0)
}

func parentsOfOpenFolder(folder *os.File) ([]FolderID, error) {
	var ids []FolderID
	current, err := unix.Dup(int(folder.Fd()))
	if err != nil {
		return nil, err
	}
	for {
		var stat unix.Stat_t
		if err := unix.Fstat(current, &stat); err != nil {
			_ = unix.Close(current)
			return nil, err
		}
		id := FolderID{Dev: uint64(stat.Dev), Ino: stat.Ino}
		if len(ids) > 0 && ids[len(ids)-1] == id {
			_ = unix.Close(current)
			return ids, nil
		}
		ids = append(ids, id)
		parent, err := openParentFolder(current)
		_ = unix.Close(current)
		if err != nil {
			return nil, err
		}
		current = parent
	}
}

func parentsOfPath(path string) ([]FolderID, error) {
	var ids []FolderID
	for current := path; ; current = filepath.Dir(current) {
		var stat unix.Stat_t
		if err := unix.Stat(current, &stat); err != nil {
			if errors.Is(err, unix.ENOENT) {
				return nil, os.ErrNotExist
			}
			return nil, err
		}
		ids = append(ids, FolderID{Dev: uint64(stat.Dev), Ino: stat.Ino})
		if current == filepath.Dir(current) {
			return ids, nil
		}
	}
}

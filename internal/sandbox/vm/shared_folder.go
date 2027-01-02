//go:build linux || darwin || windows

package vm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/waltzofpearls/deepcove/internal/sandbox"
)

// FolderID names a folder by identity rather than by path.
type FolderID struct {
	Dev uint64
	Ino uint64
}

// openSharedFolders opens every shared folder without following links and checks the folder it actually
// got, so a link swapped into a path after it was checked cannot point the VM somewhere else.
// closeFolders releases them once the VM holds its own.
func openSharedFolders(shares []Share, roots sandbox.ShareRoots) (opened []Share, closeFolders func(), err error) {
	opened = make([]Share, len(shares))
	var folders []*os.File
	closeFolders = func() {
		for _, folder := range folders {
			_ = folder.Close()
		}
	}
	for i, share := range shares {
		folder, id, err := openSharedFolder(share.HostPath, roots)
		if err != nil {
			closeFolders()
			return nil, func() {}, err
		}
		folders = append(folders, folder)
		share.HostPath, share.Folder, share.FolderID = folder.Name(), folder, id
		opened[i] = share
	}
	return opened, closeFolders, nil
}

func openSharedFolder(path string, roots sandbox.ShareRoots) (*os.File, FolderID, error) {
	folder, err := openFolderWithoutLinks(path)
	if err != nil {
		return nil, FolderID{}, fmt.Errorf("%s can't be shared: %w", path, err)
	}
	folderAndParents, err := parentsOfOpenFolder(folder)
	if err == nil {
		err = checkSharedFolder(folderAndParents, path, roots)
	}
	if err != nil {
		_ = folder.Close()
		return nil, FolderID{}, err
	}
	return folder, folderAndParents[0], nil
}

// checkSharedFolder applies the share rules to an opened folder, by identity rather than by name, so it
// judges what the VM will really get.
func checkSharedFolder(folderAndParents []FolderID, path string, roots sandbox.ShareRoots) error {
	folder := folderAndParents[0]
	for _, refused := range roots.Refused {
		refusedAndParents, err := parentsOfPath(sandbox.ResolveSymlinks(filepath.Clean(refused)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("%s can't be shared: %w", path, err)
		}
		if contains(folderAndParents, refusedAndParents[0]) || contains(refusedAndParents, folder) {
			return fmt.Errorf("%s can't be shared: %s holds deepcove's own files, and a session could change them",
				path, refused)
		}
	}
	for _, root := range roots.Allowed {
		rootAndParents, err := parentsOfPath(sandbox.ResolveSymlinks(filepath.Clean(root)))
		if err == nil && contains(folderAndParents, rootAndParents[0]) {
			return nil
		}
	}
	return fmt.Errorf("%s can't be shared: it is not inside a folder that may be shared", path)
}

func contains(ids []FolderID, id FolderID) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

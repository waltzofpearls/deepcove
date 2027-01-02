package vm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	keepsLinks         = windows.FILE_FLAG_BACKUP_SEMANTICS | windows.FILE_FLAG_OPEN_REPARSE_POINT
	followsLinks       = windows.FILE_FLAG_BACKUP_SEMANTICS
	reparseTagIsALink  = 0x20000000
	sharesEverything   = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	sharesAllButDelete = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
)

func openFolderWithoutLinks(path string) (*os.File, error) {
	handle, err := openFolderHandle(path, windows.FILE_LIST_DIRECTORY, sharesAllButDelete, keepsLinks)
	if err != nil {
		return nil, err
	}
	realPath, err := checkOpenFolder(handle, path)
	if err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	return os.NewFile(uintptr(handle), realPath), nil
}

func checkOpenFolder(handle windows.Handle, path string) (realPath string, err error) {
	if err := checkHandleIsNoLink(handle, path); err != nil {
		return "", err
	}
	for parent := filepath.Dir(path); ; parent = filepath.Dir(parent) {
		if err := checkIsNoLink(parent); err != nil {
			return "", err
		}
		if parent == filepath.Dir(parent) {
			break
		}
	}
	exactPath, err := exactPathOfHandle(handle)
	if err != nil {
		return "", err
	}
	if rest, isUNC := strings.CutPrefix(exactPath, `\\?\UNC\`); isUNC {
		return `\\` + rest, nil
	}
	return strings.TrimPrefix(exactPath, `\\?\`), nil
}

func exactPathOfHandle(handle windows.Handle) (string, error) {
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	length, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
	if err != nil {
		return "", err
	}
	if int(length) >= len(buffer) {
		return "", errors.New("the folder's path is too long")
	}
	return windows.UTF16ToString(buffer[:length]), nil
}

func openFolderHandle(path string, access, shareMode, flags uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(name, access, shareMode, nil, windows.OPEN_EXISTING, flags, 0)
}

func checkIsNoLink(path string) error {
	handle, err := openFolderHandle(path, windows.FILE_READ_ATTRIBUTES, sharesEverything, keepsLinks)
	if err != nil {
		return err
	}
	defer func() {
		_ = windows.CloseHandle(handle)
	}()
	return checkHandleIsNoLink(handle, path)
}

func checkHandleIsNoLink(handle windows.Handle, path string) error {
	var info struct {
		FileAttributes uint32
		ReparseTag     uint32
	}
	err := windows.GetFileInformationByHandleEx(handle, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)))
	if err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return fmt.Errorf("%s is not a folder", path)
	}
	isLink := info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && info.ReparseTag&reparseTagIsALink != 0
	if isLink {
		return fmt.Errorf("%s is a link", path)
	}
	return nil
}

func parentsOfOpenFolder(folder *os.File) ([]FolderID, error) {
	handle := windows.Handle(folder.Fd())
	held, err := folderIDOfHandle(handle)
	if err != nil {
		return nil, err
	}
	exactPath, err := exactPathOfHandle(handle)
	if err != nil {
		return nil, err
	}
	ids, err := folderIDs(exactPath, keepsLinks)
	if err != nil {
		return nil, err
	}
	named, err := folderID(folder.Name(), keepsLinks)
	if err != nil {
		return nil, err
	}
	if ids[0] != held || named != held {
		return nil, fmt.Errorf("%s does not name the folder that was opened", folder.Name())
	}
	return ids, nil
}

func parentsOfPath(path string) ([]FolderID, error) {
	handle, err := openFolderHandle(path, windows.FILE_READ_ATTRIBUTES, sharesEverything, followsLinks)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		return nil, os.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = windows.CloseHandle(handle)
	}()
	exactPath, err := exactPathOfHandle(handle)
	if err != nil {
		return nil, err
	}
	return folderIDs(exactPath, keepsLinks)
}

func folderIDs(path string, flags uint32) ([]FolderID, error) {
	var ids []FolderID
	for current := path; ; current = filepath.Dir(current) {
		id, err := folderID(current, flags)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
		if current == filepath.Dir(current) {
			return ids, nil
		}
	}
}

func folderID(path string, flags uint32) (FolderID, error) {
	handle, err := openFolderHandle(path, windows.FILE_READ_ATTRIBUTES, sharesEverything, flags)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		return FolderID{}, os.ErrNotExist
	}
	if err != nil {
		return FolderID{}, err
	}
	defer func() {
		_ = windows.CloseHandle(handle)
	}()
	return folderIDOfHandle(handle)
}

func folderIDOfHandle(handle windows.Handle) (FolderID, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return FolderID{}, err
	}
	return FolderID{
		Dev: uint64(info.VolumeSerialNumber),
		Ino: uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow),
	}, nil
}

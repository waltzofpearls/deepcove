package vm

import (
	"os"

	"golang.org/x/sys/windows"
)

func markSparse(file *os.File) error {
	var returned uint32
	return windows.DeviceIoControl(windows.Handle(file.Fd()), windows.FSCTL_SET_SPARSE,
		nil, 0, nil, 0, &returned, nil)
}

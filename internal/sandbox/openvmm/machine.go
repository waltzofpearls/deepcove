package openvmm

import (
	"errors"
	"os"
)

type machine struct {
	*process
	ipcDir string
}

func (m *machine) Stop() error {
	return errors.Join(m.process.Stop(), os.RemoveAll(m.ipcDir))
}

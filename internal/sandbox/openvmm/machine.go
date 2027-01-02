package openvmm

import (
	"errors"
	"os"
)

type machine struct {
	*process
	network *vmNetwork
	ipcDir  string
}

func (m *machine) Stop() error {
	return errors.Join(m.process.Stop(), m.network.Close(), os.RemoveAll(m.ipcDir))
}

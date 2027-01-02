// Package openvmm boots session VMs with OpenVMM on the Windows Hypervisor Platform.
package openvmm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/waltzofpearls/deepcove/internal/sandbox"
	"github.com/waltzofpearls/deepcove/internal/sandbox/vm"
	"github.com/waltzofpearls/deepcove/internal/sandbox/vmproc"
	"github.com/waltzofpearls/deepcove/internal/vmruntime"
)

const (
	versionTimeout = 5 * time.Second
	vsockSocket    = "vsock.sock"
	consoleSocket  = "console.sock"
	networkSocket  = "network.sock"
)

// Backend boots guests with one OpenVMM process each.
type Backend struct {
	// OpenVMM is the path to openvmm.exe.
	OpenVMM string
	// IPCDir holds one folder of sockets per running VM.
	IPCDir string
}

// Boot starts a guest and returns once OpenVMM is serving its sockets.
func (b Backend) Boot(spec vm.Spec) (vm.Machine, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}
	if err := checkSpec(spec); err != nil {
		return nil, err
	}
	ipcDir, err := vmproc.NewRunDir(b.IPCDir)
	if err != nil {
		return nil, err
	}
	p := paths{
		vsock:   filepath.Join(ipcDir, vsockSocket),
		console: filepath.Join(ipcDir, consoleSocket),
		network: filepath.Join(ipcDir, networkSocket),
		log:     filepath.Join(ipcDir, "openvmm.log"),
	}
	network, err := serveNetwork(p.network, spec.NetworkAllow)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("openvmm: serve the guest network: %w", err), os.RemoveAll(ipcDir))
	}
	proc, err := launch(b.OpenVMM, spec, p)
	if err != nil {
		return nil, errors.Join(err, network.Close(), os.RemoveAll(ipcDir))
	}
	return &machine{process: proc, network: network, ipcDir: ipcDir}, nil
}

// Version names OpenVMM when this host can run VMs with it.
func (b Backend) Version() (string, error) {
	if err := b.validate(); err != nil {
		return "", err
	}
	if err := RequireHypervisorPlatform(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, b.OpenVMM, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("openvmm: run %s --version: %w", b.OpenVMM, err)
	}
	version, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if version == "" {
		version = "openvmm " + vmruntime.OpenVMMVersion
	}
	return strings.TrimSpace(version), nil
}

// RequireUsableSocketPaths reports whether OpenVMM can be given a VM's sockets under IPCDir: the paths
// fit the socket path limit, and hold no comma or equals sign, which its console option splits on.
func (b Backend) RequireUsableSocketPaths() error {
	if strings.ContainsAny(b.IPCDir, ",=") {
		return fmt.Errorf("openvmm: a comma or equals sign in %s cannot be passed to openvmm: %w",
			b.IPCDir, sandbox.ErrNotSupported)
	}
	longest := vmproc.HostPortPath(filepath.Join(b.IPCDir, "00000000", vsockSocket), math.MaxUint32)
	return vmproc.CheckSocketPath(longest)
}

func (b Backend) validate() error {
	for name, path := range map[string]string{
		"openvmm":       b.OpenVMM,
		"ipc directory": b.IPCDir,
	} {
		if path == "" {
			return fmt.Errorf("openvmm: no %s configured: %w", name, sandbox.ErrNotSupported)
		}
	}
	return nil
}

func checkSpec(spec vm.Spec) error {
	disks := []string{spec.BaseImage, spec.ScratchImage, spec.SwapImage}
	for _, disk := range disks {
		if strings.Contains(disk, ";") {
			return fmt.Errorf("openvmm: a semicolon in %s cannot be passed to openvmm: %w", disk, sandbox.ErrNotSupported)
		}
	}
	hostPaths := append([]string{spec.KernelPath, spec.InitrdPath}, disks...)
	for _, share := range spec.Shares {
		hostPaths = append(hostPaths, share.HostPath)
	}
	for _, path := range hostPaths {
		if strings.Contains(path, ",") {
			return fmt.Errorf("openvmm: a comma in %s cannot be passed to openvmm: %w", path, sandbox.ErrNotSupported)
		}
	}
	return nil
}

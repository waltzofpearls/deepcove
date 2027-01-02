package openvmm

import (
	"fmt"

	"github.com/waltzofpearls/deepcove/internal/sandbox/vm"
)

const (
	rootComplex = "rc0"

	// skipTimerCheck stops Linux from testing the timer interrupt at boot. A late tick on a busy host
	// fails that test, and the guest then asks for an interrupt route OpenVMM does not have.
	skipTimerCheck = "no_timer_check"
)

type paths struct {
	vsock   string
	console string
	network string
	log     string
}

func args(spec vm.Spec, p paths) []string {
	out := []string{
		"--kernel", spec.KernelPath,
		"--cmdline", spec.Cmdline + " " + skipTimerCheck,
		"--processors", fmt.Sprint(spec.CPUCount),
		"--memory", fmt.Sprintf("%dM", spec.MemoryBytes>>20),
		"--guest-shutdown-action", "exit",
		"--log-file", p.log,
		"--virtio-vsock-path", p.vsock,
		"--virtio-vsock-bus", "mmio",
		"--pcie-root-complex", rootComplex,
	}
	if spec.InitrdPath != "" {
		out = append(out, "--initrd", spec.InitrdPath)
	}
	ports := 0
	nextPort := func() string {
		name := fmt.Sprintf("p%d", ports)
		ports++
		out = append(out, "--pcie-root-port", rootComplex+":"+name)
		return name
	}
	for _, disk := range diskArgs(spec) {
		out = append(out, "--virtio-blk", disk+",pcie_port="+nextPort())
	}
	out = append(out, "--virtio-net", "pcie_port="+nextPort()+":stream:"+p.network)
	out = append(out, "--virtio-console", "listen="+p.console, "--virtio-console-pcie-port", nextPort())
	if len(spec.Shares) > 0 {
		out = append(out, "--virtio-fs-bus", "mmio")
	}
	for _, share := range spec.Shares {
		device := share.Tag + "," + share.HostPath
		if share.ReadOnly {
			device += ",ro"
		}
		out = append(out, "--virtio-fs", device)
	}
	return out
}

func diskArgs(spec vm.Spec) []string {
	var out []string
	if spec.BaseImage != "" {
		out = append(out, "file:"+spec.BaseImage+",ro")
	}
	for _, disk := range []string{spec.ScratchImage, spec.SwapImage} {
		if disk != "" {
			out = append(out, "file:"+disk)
		}
	}
	return out
}

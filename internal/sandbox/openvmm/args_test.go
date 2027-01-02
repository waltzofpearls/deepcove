package openvmm

import (
	"slices"
	"testing"

	"github.com/waltzofpearls/deepcove/internal/sandbox/vm"
)

func TestArgs(t *testing.T) {
	sockets := paths{
		vsock: `C:\r\vsock.sock`, console: `C:\r\console.sock`, network: `C:\r\network.sock`, log: `C:\r\openvmm.log`,
	}
	always := []string{
		"--kernel", `C:\k\vmlinux`,
		"--cmdline", "console=hvc0 root=/dev/vda ro no_timer_check",
		"--processors", "2",
		"--memory", "4096M",
		"--guest-shutdown-action", "exit",
		"--log-file", `C:\r\openvmm.log`,
		"--virtio-vsock-path", `C:\r\vsock.sock`,
		"--virtio-vsock-bus", "mmio",
		"--pcie-root-complex", "rc0",
	}
	cases := []struct {
		name string
		spec vm.Spec
		want []string
	}{
		{
			name: "a session vm with every disk and two shared folders",
			spec: vm.Spec{
				BaseImage:    `C:\i\base.ext4`,
				ScratchImage: `C:\d\home.img`,
				SwapImage:    `C:\d\swap.img`,
				Shares: []vm.Share{
					{Tag: "share0", HostPath: `C:\Users\ana\code`},
					{Tag: "share1", HostPath: `D:\data`, ReadOnly: true},
				},
			},
			want: []string{
				"--pcie-root-port", "rc0:p0", "--virtio-blk", `file:C:\i\base.ext4,ro,pcie_port=p0`,
				"--pcie-root-port", "rc0:p1", "--virtio-blk", `file:C:\d\home.img,pcie_port=p1`,
				"--pcie-root-port", "rc0:p2", "--virtio-blk", `file:C:\d\swap.img,pcie_port=p2`,
				"--pcie-root-port", "rc0:p3", "--virtio-net", `pcie_port=p3:stream:C:\r\network.sock`,
				"--pcie-root-port", "rc0:p4",
				"--virtio-console", `listen=C:\r\console.sock`, "--virtio-console-pcie-port", "p4",
				"--virtio-fs-bus", "mmio",
				"--virtio-fs", `share0,C:\Users\ana\code`,
				"--virtio-fs", `share1,D:\data,ro`,
			},
		},
		{
			name: "an initrd with no disks and no shared folders",
			spec: vm.Spec{InitrdPath: `C:\k\initrd.gz`},
			want: []string{
				"--initrd", `C:\k\initrd.gz`,
				"--pcie-root-port", "rc0:p0", "--virtio-net", `pcie_port=p0:stream:C:\r\network.sock`,
				"--pcie-root-port", "rc0:p1",
				"--virtio-console", `listen=C:\r\console.sock`, "--virtio-console-pcie-port", "p1",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := tc.spec
			spec.KernelPath = `C:\k\vmlinux`
			spec.Cmdline = "console=hvc0 root=/dev/vda ro"
			spec.CPUCount = 2
			spec.MemoryBytes = 4 << 30
			want := append(slices.Clone(always), tc.want...)
			if got := args(spec, sockets); !slices.Equal(got, want) {
				t.Errorf("args =\n%q\nwant\n%q", got, want)
			}
		})
	}
}

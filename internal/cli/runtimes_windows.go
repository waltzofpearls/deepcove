package cli

import (
	"context"
	"path/filepath"
	"runtime"

	"github.com/waltzofpearls/deepcove/internal/config"
	"github.com/waltzofpearls/deepcove/internal/sandbox"
	"github.com/waltzofpearls/deepcove/internal/sandbox/openvmm"
	"github.com/waltzofpearls/deepcove/internal/session"
	"github.com/waltzofpearls/deepcove/internal/vmassets"
	"github.com/waltzofpearls/deepcove/internal/vmruntime"
)

var (
	hostCanRunVMs = openvmm.RequireHypervisorPlatform
	vmSocketDir   = ensureIPCDir
)

func newVMRuntime(deps runtimeDeps) runtimeEntry {
	if runtime.GOARCH != vmruntime.OpenVMMArch || !openvmm.HostIsX64() {
		deps.logger.Info("no vm runtime on this host: openvmm is not built for it", "arch", runtime.GOARCH)
		return runtimeEntry{}
	}
	if err := hostCanRunVMs(); err != nil {
		deps.logger.Warn("openvmm runtime unavailable", "err", err)
		return runtimeEntry{name: session.RuntimeOpenVMM, missing: session.MissingStartFailed}
	}
	guestInit, err := resolveGuestInit(deps.cfg)
	if err != nil {
		deps.logger.Info("openvmm runtime needs setup: no guest init binary", "err", err)
		return runtimeEntry{name: session.RuntimeOpenVMM, missing: session.MissingGuestInit}
	}
	kernel, ok := resolveKernel(deps.cfg)
	if !ok {
		deps.logger.Info("openvmm runtime needs setup: no guest kernel downloaded",
			"hint", "set it up from the dashboard, or point DEEPCOVE_VM_KERNEL at your own")
		return runtimeEntry{name: session.RuntimeOpenVMM, missing: session.MissingKernel}
	}
	hypervisor, ok := resolveOpenVMM(deps.cfg)
	if !ok {
		deps.logger.Info("openvmm runtime needs setup: openvmm is not downloaded",
			"hint", "set it up from the dashboard")
		return runtimeEntry{name: session.RuntimeOpenVMM, missing: session.MissingHostBinaries}
	}
	ipcDir, err := vmSocketDir(deps.cfg.DataDir)
	if err != nil {
		deps.logger.Warn("openvmm runtime unavailable", "err", err)
		return runtimeEntry{name: session.RuntimeOpenVMM, missing: session.MissingStartFailed}
	}

	backend := openvmm.Backend{OpenVMM: hypervisor.path, IPCDir: filepath.Join(ipcDir, "vm")}
	if err := backend.RequireUsableSocketPaths(); err != nil {
		deps.logger.Warn("openvmm runtime unavailable: its sockets cannot go under this user's folder", "err", err)
		return runtimeEntry{name: session.RuntimeOpenVMM, missing: session.MissingStartFailed}
	}
	if removed, err := backend.SweepLeftovers(); err != nil {
		deps.logger.Warn("could not clear out what a previous run left behind", "err", err)
	} else if removed > 0 {
		deps.logger.Info("cleared out what a previous run left behind", "folders", removed)
	}

	driver, err := deps.vmDriver(session.RuntimeOpenVMM, backend, kernel, guestInit)
	if err != nil {
		deps.logger.Warn("openvmm runtime unavailable", "err", err)
		return runtimeEntry{name: session.RuntimeOpenVMM, missing: session.MissingStartFailed}
	}
	deps.logger.Info("openvmm runtime available", "ipc_dir", ipcDir)
	logVMAssets(deps.logger, kernel, guestInit, hypervisor)
	return vmRuntimeEntry(session.RuntimeOpenVMM, driver)
}

func resolveOpenVMM(cfg *config.Config) (vmAsset, bool) {
	return downloadedAsset(cfg, vmassets.OpenVMM(runtime.GOARCH))
}

func registerVMInstaller(deps runtimeDeps, set *runtimeSet) {
	deps.svc.SetRuntimeInstaller(session.RuntimeOpenVMM,
		func(ctx context.Context, report func(sandbox.PullProgress)) error {
			wanted := []vmassets.Artifact{
				vmassets.GuestKernel(runtime.GOARCH),
				vmassets.OpenVMM(runtime.GOARCH),
			}
			if err := downloadVMAssets(ctx, deps.cfg, wanted, report); err != nil {
				return err
			}
			report(sandbox.PullProgress{Status: "Starting the runtime"})
			return registerInstalledRuntime(ctx, deps.svc, deps.cfg, deps.logger, set, newVMRuntime(deps))
		})
}

package cli

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/waltzofpearls/deepcove/internal/session"
)

const (
	piNodeDownload    = "https://nodejs.org/dist/v%[1]s/node-v%[1]s-win-x64.zip"
	piReleaseDownload = "https://pi.dev/api/installer/releases/%s/%s"
	piInstalledMarker = "installed-version"
)

func piInstallDir(home string) string {
	return filepath.Join(home, "deepcove-pi")
}

func piNodeProgram(home string) string {
	return filepath.Join(piInstallDir(home), "node", "node.exe")
}

func installPi(ctx context.Context, home string) (string, error) {
	dest := piInstallDir(home)
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return "", err
	}
	nodeDir := filepath.Join(dest, "node")
	if _, err := os.Stat(piNodeProgram(home)); err != nil {
		archive := filepath.Join(dest, "node.zip")
		if err := downloadFile(ctx, fmt.Sprintf(piNodeDownload, session.PiNodeVersion), archive); err != nil {
			return "", err
		}
		if err := unpackNode(archive, nodeDir); err != nil {
			return "", err
		}
		if err := os.Remove(archive); err != nil {
			return "", err
		}
	}
	for _, name := range []string{"package.json", "package-lock.json"} {
		url := fmt.Sprintf(piReleaseDownload, session.PiVersion, name)
		if err := downloadFile(ctx, url, filepath.Join(dest, name)); err != nil {
			return "", err
		}
	}
	npm := filepath.Join(nodeDir, "node_modules", "npm", "bin", "npm-cli.js")
	cmd := exec.CommandContext(ctx, piNodeProgram(home), npm, "ci", "--ignore-scripts", "--no-audit", "--no-fund")
	cmd.Dir = dest
	cmd.Env = append(os.Environ(), "PATH="+nodeDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), err
	}
	return string(out), os.WriteFile(filepath.Join(dest, piInstalledMarker), []byte(session.PiVersion), 0o600)
}

func unpackNode(archive, nodeDir string) error {
	unfinished := nodeDir + ".unfinished"
	for _, folder := range []string{unfinished, nodeDir} {
		if err := os.RemoveAll(folder); err != nil {
			return err
		}
	}
	if err := unzipWithoutTopFolder(archive, unfinished); err != nil {
		return err
	}
	return os.Rename(unfinished, nodeDir)
}

func piOnPath() (string, []string, bool) {
	return "", nil, false
}

func installedPi(home string) (string, []string, bool) {
	dest := piInstallDir(home)
	version, err := os.ReadFile(filepath.Join(dest, piInstalledMarker))
	if err != nil || string(version) != session.PiVersion {
		return "", nil, false
	}
	cli := filepath.Join(dest, "node_modules", "@earendil-works", "pi-coding-agent", "dist", "bundle", "cli.js")
	return piNodeProgram(home), []string{cli}, true
}

func piHomeEnv(home string) []string {
	return []string{"HOME=" + home, "USERPROFILE=" + home}
}

func downloadFile(ctx context.Context, url, path string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, response.Status)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(file, response.Body); err != nil {
		_ = file.Close()
		return fmt.Errorf("download %s: %w", url, err)
	}
	return file.Close()
}

func unzipWithoutTopFolder(archive, dest string) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	for _, entry := range reader.File {
		_, inside, found := strings.Cut(entry.Name, "/")
		if !found || inside == "" {
			continue
		}
		if !filepath.IsLocal(inside) {
			return fmt.Errorf("unzip %s: %s leaves the folder", archive, entry.Name)
		}
		target := filepath.Join(dest, inside)
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
			continue
		}
		if err := unzipFile(entry, target); err != nil {
			return err
		}
	}
	return nil
}

func unzipFile(entry *zip.File, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	source, err := entry.Open()
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(file, source); err != nil { //nolint:gosec // the archive is Node's own release
		_ = file.Close()
		return err
	}
	return file.Close()
}

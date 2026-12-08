//go:build !windows

package cli

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPiOnThisNode_run(t *testing.T) {
	cases := []struct {
		name    string
		pi      string
		wantErr string
	}{
		{name: "pi runs with the config folder it was given", pi: "#!/bin/sh\necho \"$PI_CODING_AGENT_DIR $*\" > \"$HOME/ran\"\n"},
		{name: "what pi says when it fails is passed on", pi: "#!/bin/sh\necho 'no such provider' >&2\nexit 3\n", wantErr: "no such provider"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			node := newPiOnThisNode(context.Background(), dataDir, slog.New(slog.DiscardHandler))
			// A stand-in already in its home, so nothing is installed. PATH has no other pi.
			bin := filepath.Join(node.home, ".local", "bin")
			if err := os.MkdirAll(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "pi"), []byte(tc.pi), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", "/usr/bin:/bin")

			err := node.run(context.Background(), "/config/folder", "auth", "check")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want it to say %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			ran, _ := os.ReadFile(filepath.Join(node.home, "ran"))
			if got := strings.TrimSpace(string(ran)); got != "/config/folder auth check" {
				t.Errorf("pi ran with %q, want the config folder and the arguments", got)
			}
		})
	}
}

func TestPiOnThisNode_run_InstallsPiOutsideTheRequest(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	node := newPiOnThisNode(context.Background(), t.TempDir(), slog.New(slog.DiscardHandler))
	finish := make(chan struct{})
	installs := make(chan time.Duration, 4)
	node.install = func(ctx context.Context, home, _ string) (string, error) {
		deadline, _ := ctx.Deadline()
		installs <- time.Until(deadline)
		<-finish
		bin := filepath.Join(home, ".local", "bin")
		if err := os.MkdirAll(bin, 0o700); err != nil {
			return "", err
		}
		return "", os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/bin/sh\n"), 0o700)
	}

	// A request with less time than the install needs, twice.
	for range 2 {
		request, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		err := node.run(request, "/config/folder", "auth", "check")
		cancel()
		if !errors.Is(err, errPiIsBeingInstalled) {
			t.Fatalf("err = %v, want to be told pi is being installed", err)
		}
	}
	if budget := <-installs; budget < time.Minute {
		t.Errorf("the install was given %s, want its own five minutes", budget)
	}
	close(finish)
	for range 200 {
		if err := node.run(context.Background(), "/config/folder", "auth", "check"); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := node.run(context.Background(), "/config/folder", "auth", "check"); err != nil {
		t.Errorf("after the install: %v", err)
	}
	if len(installs) != 0 {
		t.Errorf("pi was installed %d more times, want once", len(installs))
	}
}

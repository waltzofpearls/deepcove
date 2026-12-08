package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
			node := newPiOnThisNode(dataDir)
			// A stand-in already in the agent home, so nothing is installed. PATH has no other pi.
			bin := filepath.Join(node.agentHome, ".local", "bin")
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
			ran, _ := os.ReadFile(filepath.Join(node.agentHome, "ran"))
			if got := strings.TrimSpace(string(ran)); got != "/config/folder auth check" {
				t.Errorf("pi ran with %q, want the config folder and the arguments", got)
			}
		})
	}
}

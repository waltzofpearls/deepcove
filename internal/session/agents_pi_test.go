package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunPi(t *testing.T) {
	cases := []struct {
		name          string
		proxyEnv      []string
		wantConfigDir string
		wantModels    string
	}{
		{name: "its own login leaves Pi's config folder alone"},
		{
			name:          "the LLM proxy gets a config folder of its own that points Pi at the host",
			proxyEnv:      []string{"DEEPCOVE_LLM_BASE_URL=http://127.0.0.1:9000/llm", "DEEPCOVE_LLM_TOKEN=deepcove-s1"},
			wantConfigDir: "CONFIG",
			wantModels:    `"anthropic": {"baseUrl": "http://127.0.0.1:9000/llm", "apiKey": "$DEEPCOVE_LLM_TOKEN"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home, config := t.TempDir(), filepath.Join(t.TempDir(), "pi")
			// Stands in for Pi: prints what it was started with.
			pi := filepath.Join(home, "pi")
			stub := "#!/bin/sh\necho \"args $*\"\necho \"config ${PI_CODING_AGENT_DIR:-}\"\necho \"tmux ${TMUX:-}\"\n"
			if err := os.WriteFile(pi, []byte(stub), 0o700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-c", piRun+"run_pi "+pi+" "+config)
			cmd.Env = append([]string{
				"PATH=" + os.Getenv("PATH"), "HOME=" + home, "DEEPCOVE_SESSION_ID=s1",
				"TMUX=/tmp/tmux-socket,1,0",
			}, tc.proxyEnv...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("run_pi: %v\n%s", err, out)
			}
			want := "args --session-id s1 --session-dir " + home + "/.pi/agent/sessions\n" +
				"config " + strings.Replace(tc.wantConfigDir, "CONFIG", config, 1) + "\ntmux \n"
			if string(out) != want {
				t.Errorf("pi was started with:\n%s\nwant:\n%s", out, want)
			}
			models, _ := os.ReadFile(filepath.Join(config, "models.json"))
			if !strings.Contains(string(models), tc.wantModels) {
				t.Errorf("models.json = %q, want it to hold %q", models, tc.wantModels)
			}
		})
	}
}

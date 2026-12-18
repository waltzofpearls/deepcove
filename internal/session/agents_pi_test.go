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

func TestRunPi_UsesTheNodesKeysThroughTheKeyProxy(t *testing.T) {
	const standIns = "ANTHROPIC_API_KEY=deepcove-s1 OPENAI_API_KEY=sk-deepcove-s1"
	cases := []struct {
		name string
		// standIns is what the host gave the session, empty when it shares no keys.
		standIns string
		// ownKey is an OpenAI key the session already has, from its image or its own settings.
		ownKey string
		// ownLists says the image names a private certificate of its own for Node and for curl.
		ownLists bool
		// hasProxy says the guest has the key proxy's pieces. hasUnshare and canMount say whether the
		// image can give Pi a view of its own.
		hasProxy, hasUnshare, canMount bool
		wantScoped                     bool
		wantOpenAI                     string
	}{
		{
			name: "the stand-ins and the proxy's pieces start Pi scoped", standIns: standIns,
			hasProxy: true, hasUnshare: true, canMount: true, wantScoped: true, wantOpenAI: "sk-deepcove-s1",
		},
		{
			name: "a key the session already has wins over its stand-in", standIns: standIns, ownKey: "sk-the-users-own",
			hasProxy: true, hasUnshare: true, canMount: true, wantScoped: true, wantOpenAI: "sk-the-users-own",
		},
		{
			name: "a list of certificates the image names keeps what it has", standIns: standIns, ownLists: true,
			hasProxy: true, hasUnshare: true, canMount: true, wantScoped: true, wantOpenAI: "sk-deepcove-s1",
		},
		{name: "a VM from before the key proxy starts Pi as it always did", standIns: standIns, hasUnshare: true, canMount: true},
		{name: "an image without unshare starts Pi as it always did", standIns: standIns, hasProxy: true, canMount: true},
		{name: "an image where the mount fails starts Pi as it always did", standIns: standIns, hasProxy: true, hasUnshare: true},
		{name: "a session that shares no keys starts Pi as it always did", hasProxy: true, hasUnshare: true, canMount: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home, tools := t.TempDir(), t.TempDir()
			// A space in the folder's name, as a home folder can have.
			state := filepath.Join(home, "the state")
			proxyHosts, ca, vmTrusts := filepath.Join(home, "proxy-hosts"), filepath.Join(home, "ca.pem"), filepath.Join(home, "vm-trusts.pem")
			private := filepath.Join(home, "private.pem")
			files := map[string]string{ca: "THE HOST'S CERTIFICATE\n", vmTrusts: "WHAT THE VM TRUSTS\n", private: "THE IMAGE'S PRIVATE CERTIFICATE"}
			if tc.hasProxy {
				files[proxyHosts] = "made by the guest init\n"
			}
			for path, body := range files {
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// Stands in for Pi: prints the keys and the certificates it was started with.
			pi := filepath.Join(home, "pi")
			mount := "#!/bin/sh\necho \"mount $*\"\n"
			if !tc.canMount {
				mount = "#!/bin/sh\nexit 1\n"
			}
			stubs := map[string]string{
				pi: "#!/bin/sh\necho \"pi anthropic=${ANTHROPIC_API_KEY:-} openai=${OPENAI_API_KEY:-} node=${NODE_EXTRA_CA_CERTS:-} others=${SSL_CERT_FILE:-},${REQUESTS_CA_BUNDLE:-},${CURL_CA_BUNDLE:-}\"\n",
				// Stand in for the real ones, which need root and Linux: they say what they were asked to do.
				filepath.Join(tools, "mount"): mount,
			}
			if tc.hasUnshare {
				stubs[filepath.Join(tools, "unshare")] = "#!/bin/sh\nshift\nexec \"$@\"\n"
			}
			for path, body := range stubs {
				if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			// The few real tools the script needs, and nothing else, so this machine's own unshare is not found.
			for _, tool := range []string{"sh", "env", "mkdir", "cat"} {
				path, err := exec.LookPath(tool)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path, filepath.Join(tools, tool)); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(filepath.Join(tools, "sh"), "-c", piRun+"run_pi "+pi+" '"+state+"'")
			cmd.Env = []string{
				"PATH=" + tools, "HOME=" + home, "DEEPCOVE_SESSION_ID=s1",
				"DEEPCOVE_KEY_PROXY_NAMES=api.anthropic.com api.openai.com",
				"DEEPCOVE_KEY_PROXY_HOSTS=" + proxyHosts, "DEEPCOVE_KEY_PROXY_CA=" + ca, "SSL_CERT_FILE=" + vmTrusts,
			}
			if tc.standIns != "" {
				cmd.Env = append(cmd.Env, "DEEPCOVE_PROXIED_KEYS="+tc.standIns)
			}
			if tc.ownKey != "" {
				cmd.Env = append(cmd.Env, "OPENAI_API_KEY="+tc.ownKey)
			}
			if tc.ownLists {
				cmd.Env = append(cmd.Env, "NODE_EXTRA_CA_CERTS="+private, "CURL_CA_BUNDLE="+private)
			}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("run_pi: %v\n%s", err, out)
			}
			// Each variable gets a list of its own, named after it.
			listFor := func(variable string) string {
				return filepath.Join(state, variable+".pem")
			}
			want := "pi anthropic= openai= node= others=" + vmTrusts + ",,\n"
			if tc.wantScoped {
				// The first mount is the try, the second the one Pi runs under.
				mounted := "mount --bind " + filepath.Join(state, "hosts") + " /etc/hosts\n"
				want = mounted + mounted + "pi anthropic=deepcove-s1 openai=" + tc.wantOpenAI + " node=" + listFor("NODE_EXTRA_CA_CERTS") +
					" others=" + listFor("SSL_CERT_FILE") + "," + listFor("REQUESTS_CA_BUNDLE") + "," + listFor("CURL_CA_BUNDLE") + "\n"
			}
			if string(out) != want {
				t.Fatalf("pi was started as:\n%s\nwant:\n%s", out, want)
			}
			if !tc.wantScoped {
				return
			}
			if hosts, _ := os.ReadFile(filepath.Join(state, "hosts")); !strings.HasPrefix(string(hosts), "127.0.0.1 api.anthropic.com api.openai.com\n") {
				t.Errorf("the session's hosts file starts with %q, want the providers' names first", hosts)
			}
			// A variable the image left alone gets what the VM trusts, and Node, which adds to what it has
			// built in, gets the host's alone. The image's list ends with no line break, so one is put in.
			wantLists := map[string]string{
				"SSL_CERT_FILE": "WHAT THE VM TRUSTS\n", "REQUESTS_CA_BUNDLE": "WHAT THE VM TRUSTS\n",
				"CURL_CA_BUNDLE": "WHAT THE VM TRUSTS\n", "NODE_EXTRA_CA_CERTS": "",
			}
			if tc.ownLists {
				wantLists["CURL_CA_BUNDLE"], wantLists["NODE_EXTRA_CA_CERTS"] = "THE IMAGE'S PRIVATE CERTIFICATE", "THE IMAGE'S PRIVATE CERTIFICATE"
			}
			for variable, wantList := range wantLists {
				if list, _ := os.ReadFile(listFor(variable)); string(list) != wantList+"\nTHE HOST'S CERTIFICATE\n" {
					t.Errorf("the list for %s is %q, want %q and then the host's certificate on a line of its own", variable, list, wantList)
				}
			}
		})
	}
}

package session

import (
	"strings"
	"testing"
)

func TestAgents_EveryAgentCanLogInInsideItsSession(t *testing.T) {
	for _, agent := range allAgents() {
		if len(agent.LoginModes) == 0 || agent.LoginModes[0] != LoginInSession {
			t.Errorf("%s: login modes %v, want logging in inside the session first, the mode every vendor allows",
				agent.Name, agent.LoginModes)
		}
	}
}

func TestPiInstallScript_PinsTheSameVersions(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{name: "the pi release", want: "pi_version=" + PiVersion + "\n"},
		{name: "the node pi runs on", want: "node_version=" + PiNodeVersion + "\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(piInstall, tc.want) {
				t.Errorf("agents/pi_install.sh does not carry %q", strings.TrimSpace(tc.want))
			}
		})
	}
}

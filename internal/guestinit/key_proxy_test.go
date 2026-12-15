package guestinit

import "testing"

func TestHostsWithProviders(t *testing.T) {
	providers := []string{"api.anthropic.com", "api.openai.com"}
	cases := []struct {
		name      string
		hostsFile string
		providers []string
		want      string
	}{
		{
			name:      "the providers are added after what the guest already has",
			hostsFile: "127.0.0.1 localhost\n::1 localhost\n", providers: providers,
			want: "127.0.0.1 localhost\n::1 localhost\n127.0.0.1 api.anthropic.com api.openai.com\n",
		},
		{
			name:      "an earlier line for only a provider is dropped, since the first match would win",
			hostsFile: "127.0.0.1 localhost\n203.0.113.9 api.anthropic.com\n", providers: providers,
			want: "127.0.0.1 localhost\n127.0.0.1 api.anthropic.com api.openai.com\n",
		},
		{
			name:      "a provider's name is taken off a line, and the other names on it stay",
			hostsFile: "127.0.0.1 localhost api.openai.com\n203.0.113.9 api.anthropic.com mirror # the team's mirror\n", providers: providers,
			want: "127.0.0.1 localhost\n203.0.113.9 mirror # the team's mirror\n127.0.0.1 api.anthropic.com api.openai.com\n",
		},
		{
			name:      "a provider named only in a comment changes nothing",
			hostsFile: "# api.anthropic.com is elsewhere\n10.0.0.5 gateway # not api.openai.com\n", providers: providers,
			want: "# api.anthropic.com is elsewhere\n10.0.0.5 gateway # not api.openai.com\n127.0.0.1 api.anthropic.com api.openai.com\n",
		},
		{name: "a guest with no hosts file", providers: providers, want: "127.0.0.1 api.anthropic.com api.openai.com\n"},
		{name: "no providers leaves the file as it is", hostsFile: "127.0.0.1 localhost\n", want: "127.0.0.1 localhost\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hostsWithProviders(tc.hostsFile, tc.providers); got != tc.want {
				t.Errorf("hostsWithProviders = %q, want %q", got, tc.want)
			}
		})
	}
}

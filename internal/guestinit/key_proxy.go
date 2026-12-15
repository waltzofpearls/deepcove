package guestinit

import "strings"

// hostsWithProviders is the guest's hosts file with the providers' names added, pointing at the guest
// itself, where a local port leads to the host's key proxy. A provider's name is taken off any earlier
// line, since the first match wins. Every other name on that line stays.
func hostsWithProviders(hostsFile string, providers []string) string {
	isProvider := map[string]bool{}
	for _, provider := range providers {
		isProvider[provider] = true
	}
	var kept []string
	for _, line := range strings.Split(strings.TrimRight(hostsFile, "\n"), "\n") {
		if hostsFile == "" {
			break
		}
		if line, isKept := withoutNames(line, isProvider); isKept {
			kept = append(kept, line)
		}
	}
	if len(providers) > 0 {
		kept = append(kept, "127.0.0.1 "+strings.Join(providers, " "))
	}
	return strings.Join(kept, "\n") + "\n"
}

// withoutNames is one line of a hosts file with the unwanted names taken off it. A line that names none
// of them comes back as it was written. isKept is false for a line left with an address and no name.
func withoutNames(line string, unwanted map[string]bool) (rest string, isKept bool) {
	entry, comment, hasComment := strings.Cut(line, "#")
	fields := strings.Fields(entry)
	if len(fields) < 2 {
		return line, true
	}
	names := make([]string, 0, len(fields)-1)
	for _, name := range fields[1:] {
		if !unwanted[name] {
			names = append(names, name)
		}
	}
	switch {
	case len(names) == len(fields)-1:
		return line, true
	case len(names) == 0:
		return "", false
	}
	rest = fields[0] + " " + strings.Join(names, " ")
	if hasComment {
		rest += " #" + comment
	}
	return rest, true
}

package tools

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Instructions are what a client is told on connecting, after what go-kt says of every server: the rules that hold between these tools, said
// once so that no tool's description has to.
var Instructions = []string{
	"Every list takes limit (100 unless given, 1000 at most) and offset, and answers total, offset and, while there is another page, the next_offset to pass back as offset.",
	"A device and its configuration are named the same way: its configuration file name, as config_read and device_list give it (plug.yaml). A config_read gives the current content, which a config_write sends back changed.",
	"No secret from secrets.yaml and no encryption key is ever shown: no tool reads, changes or searches secrets.yaml. A password typed into a configuration itself, not taken with !secret, is shown by config_read, since config_write sends the content back whole; searches and old versions hide it.",
	"device_info and device_states talk to the device itself, so it must be reachable from where this server runs; pass address when the dashboard reaches it another way. device_logs goes through the dashboard.",
}

// has reports whether any of the texts holds the words asked for, whatever their case. Nothing asked for is held by everything.
func has(query string, texts ...string) bool {
	if query == "" {
		return true
	}

	query = strings.ToLower(query)
	for _, t := range texts {
		if strings.Contains(strings.ToLower(t), query) {
			return true
		}
	}

	return false
}

// checkName refuses a file no tool may touch: secrets.yaml, which holds the secret values themselves, and anything in a hidden folder such as
// .esphome, where the dashboard keeps its own state. The dashboard serves both by name, so this is the only thing keeping them out of an answer.
func checkName(name string) error {
	if isPrivate(name) {
		return fmt.Errorf("%s is not a device's configuration, and no tool reads or changes it: secrets and the dashboard's own files stay out of reach", name)
	}

	return nil
}

// isPrivate reports whether a file name is one checkName refuses, whatever its case or the folders before it.
func isPrivate(name string) bool {
	name = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(name, "\\", "/")))
	if base := path.Base(name); base == "secrets.yaml" || base == "secrets.yml" {
		return true
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") && part != "." && part != ".." {
			return true
		}
	}

	return false
}

// field is a text field of an answer the dashboard gives as a plain map, "" when it is not there or not text.
func field(m map[string]any, name string) string {
	s, ok := m[name].(string)
	if !ok {
		return ""
	}

	return s
}

// secretSetting matches a line of YAML, or of a diff of it, that sets a password, key, token or secret, and what it sets it to.
var secretSetting = regexp.MustCompile(`(?i)^([+ -]?\s*(?:-\s+)?[a-z_]*(?:password|passwd|key|token|secret|psk)\s*:\s*)(\S.*)$`)

// hideValues hides the value of each line that sets a password, key, token or secret in place rather than with !secret, for an answer that is
// never written back: a search, an old version, a diff.
func hideValues(lines ...string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = line
		if m := secretSetting.FindStringSubmatch(line); len(m) == 3 && !strings.HasPrefix(m[2], "!secret") {
			out[i] = m[1] + "<hidden>"
		}
	}

	return out
}

// hideValuesIn is hideValues over the lines of a whole text.
func hideValuesIn(text string) string {
	return strings.Join(hideValues(strings.Split(text, "\n")...), "\n")
}

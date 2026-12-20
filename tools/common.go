package tools

import (
	"strings"
)

// Instructions are what a client is told on connecting, after what go-kt says of every server: the rules that hold between these tools, said
// once so that no tool's description has to.
var Instructions = []string{
	"Every list takes limit (100 unless given, 1000 at most) and offset, and answers total, offset and, while there is another page, the next_offset to pass back as offset.",
	"A device and its configuration are named the same way: its configuration file name, as config_read and device_list give it (plug.yaml). A config_read gives the current content, which a config_write sends back changed.",
	"No password, encryption key, OTA password or secret from secrets.yaml is ever shown: a configuration is answered with those values hidden unless it is read for writing back.",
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

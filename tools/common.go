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

const (
	// defaultLimit is a page of a list asked for with no limit.
	defaultLimit = 100
	// maxLimit caps a page: a limit of a million is one call reading every device into a client's context.
	maxLimit = 1000
)

// pageIn is how every list is paged: the same limit and offset whatever is listed.
type pageIn struct {
	Limit  int `json:"limit,omitempty"  jsonschema:"rows to return, default 100, at most 1000"`
	Offset int `json:"offset,omitempty" jsonschema:"rows to skip: a previous page's next_offset"`
}

// pageOut is what every list answers beside its rows: how many there are in all, where this page starts, and where the next one does.
type pageOut struct {
	Total      int `json:"total"                 jsonschema:"rows there are in all, of which this page is a slice"`
	Offset     int `json:"offset"                jsonschema:"where this page starts"`
	NextOffset int `json:"next_offset,omitempty" jsonschema:"pass back as offset for the next page; absent on the last"`
}

// pageRows is one page of a list held whole: at most limit rows from offset, and where they sit in the whole.
func pageRows[T any](all []T, in pageIn) ([]T, pageOut) {
	limit := in.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	limit, offset := min(limit, maxLimit), max(in.Offset, 0)

	from := min(offset, len(all))
	rows := all[from:min(from+limit, len(all))]

	out := pageOut{Total: len(all), Offset: offset}
	if len(rows) > 0 && offset+len(rows) < len(all) {
		out.NextOffset = offset + len(rows)
	}

	return rows, out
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

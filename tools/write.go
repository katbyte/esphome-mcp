package tools

import (
	"fmt"
	"strings"
)

// dryRunIn is what every tool that changes something takes beside what it changes: a dry run, which changes nothing and says what would be.
type dryRunIn struct {
	DryRun bool `json:"dry_run,omitempty" jsonschema:"change nothing, and answer with what would be"`
}

// changes is what one call changed, or would have, said a line at a time.
type changes struct {
	dry  bool
	said []string
}

// did records one change, and reports whether it is to be made: with a dry run it is said and not made.
func (c *changes) did(format string, args ...any) bool {
	text := fmt.Sprintf(format, args...)
	if c.dry {
		text = "would have " + afterWouldHave(text)
	}
	c.said = append(c.said, text)

	return !c.dry
}

// afterWouldHave is a change said in the past as it reads after "would have": "gave", "ran" and "took" are the words said first here that take
// another form there.
func afterWouldHave(text string) string {
	for past, after := range map[string]string{"gave ": "given ", "ran ": "run ", "took ": "taken ", "built ": "built ", "wrote ": "written "} {
		if rest, found := strings.CutPrefix(text, past); found {
			return after + rest
		}
	}

	return text
}

// list is what was said, [] for nothing.
func (c *changes) list() []string {
	if c.said == nil {
		return []string{}
	}

	return c.said
}

package main

// reshaped.go is the records that change what they are sent as in a __post_serialize__, which a reading of their fields cannot see.

import (
	"fmt"
	"slices"
	"strings"

	"github.com/katbyte/pandorest/python"
)

// reshaped is each record that changes itself on the way out, with what it changes. A record that does so with no entry here, or an entry for one
// that no longer does, fails the spec, so a change on either side is seen rather than read wrong.
var reshaped = map[string]func(c *class) error{
	// the stamp of when a device went offline is sent as how long ago that was
	"DeviceRuntimeState": func(c *class) error {
		return renameField(c, "offline_since", "offline_seconds", "float | None")
	},
}

// reshape applies reshaped to the records it names, and fails on a record that reshapes itself unnamed, or a name that no longer does.
func (s *source) reshape(fixes map[string]func(c *class) error) error {
	var problems []string
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for n := range s.classes {
			if !yield(n) {
				return
			}
		}
	}) {
		c := s.classes[name]
		fix, ok := fixes[name]
		switch {
		case c.Reshaped && !ok:
			problems = append(problems, fmt.Sprintf("%s (%s) changes what it is sent as in __post_serialize__: say how in reshaped.go", name, c.Source))
		case ok && !c.Reshaped:
			problems = append(problems, name+" no longer changes what it is sent as: take it out of reshaped.go")
		case ok:
			if err := fix(c); err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", name, err))
			}
		default:
		}
	}
	for name := range fixes {
		if _, ok := s.classes[name]; !ok {
			problems = append(problems, fmt.Sprintf("reshaped.go names %s, which this release does not have", name))
		}
	}

	if len(problems) > 0 {
		return fmt.Errorf("records sent other than as written:\n  %s", strings.Join(problems, "\n  "))
	}

	return nil
}

// renameField gives a field the name and type it is sent under.
func renameField(c *class, from, to, typ string) error {
	i := slices.IndexFunc(c.Fields, func(f classField) bool { return f.Name == from })
	if i < 0 {
		return fmt.Errorf("has no field %s", from)
	}

	t, err := python.ParseExpr(typ)
	if err != nil {
		return err
	}
	c.Fields[i].Name, c.Fields[i].Type = to, t

	return nil
}

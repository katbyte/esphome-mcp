package main

// document.go writes what the source holds as the list of methods pandorest reads for a server talked to over a socket.

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/katbyte/esphome-mcp/sdk/pandorest/workarounds"
)

// service is the name the documents and the generated package go by.
const service = workarounds.Service

// method is one command in the list of methods.
type method struct {
	Description *string      `json:"description"`
	Roles       []string     `json:"roles"`
	Accepts     []*described `json:"accepts"`
	Returns     []*described `json:"returns"`
	// Source is where the command is declared, for whoever reads the list. pandorest does not read it.
	Source string `json:"source"`
}

// className is a command's name as a type's: devices/get_config is DevicesGetConfig.
func className(command string) string {
	var out strings.Builder
	for word := range strings.FieldsFuncSeq(command, func(r rune) bool { return r == '/' || r == '.' || r == '_' || r == '-' }) {
		out.WriteString(strings.ToUpper(word[:1]) + word[1:])
	}

	return out.String()
}

// streamNote is the description of a command that streams, which its generated method only starts.
const streamNote = "Streams: answers with events until it ends or is stopped. Call it through the connection's Stream."

// methods is every command as the list of methods describes it.
func (s *source) methods(sh *shaper) map[string]*method {
	out := map[string]*method{}
	for _, c := range s.commands {
		m := &method{Roles: []string{"user"}, Accepts: []*described{}, Source: c.Source}
		if c.Name == "auth/login" {
			m.Roles = []string{}
		}

		// a command takes its fields by name, so they are one record: the one parameter the method has
		if len(c.Params) > 0 {
			needed := false
			fields := &described{Type: "object", Title: className(c.Name) + "Fields", Name: "fields", Properties: map[string]*described{}}
			for _, p := range c.Params {
				sh.where = c.Name + " " + p.Name
				d := sh.describe(p.Type)
				d.Name, d.Required = p.Name, new(p.Required)
				fields.Properties[p.Name] = d
				needed = needed || p.Required
			}
			fields.Required = &needed
			m.Accepts = append(m.Accepts, fields)
		}

		switch {
		case c.Streams:
			m.Description = new(streamNote)
			m.Returns = []*described{{Type: "null"}}
		case c.Returns == nil:
			// a method that says nothing of its answer answers whatever it does
			m.Returns = []*described{{Title: className(c.Name) + "Result"}}
		default:
			sh.where = c.Name + " answer"
			r := sh.describe(c.Returns)
			if r.Title == "" && r.Type != "null" {
				r.Title = className(c.Name) + "Result"
			}
			m.Returns = []*described{r}
		}

		out[c.Name] = m
	}

	return out
}

// write writes the list of methods into dir as devicebuilder-methods-<release>.json and answers the file's path.
func (s *source) write(dir string, methods map[string]*method) (string, error) {
	b, err := json.MarshalIndent(methods, "", "  ")
	if err != nil {
		return "", err
	}

	file := filepath.Join(dir, fmt.Sprintf("%s-methods-%s.json", service, s.release))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}

	return file, os.WriteFile(file, append(b, '\n'), 0o644) //nolint:gosec // the document is checked in and read by everyone
}

// groups counts the commands in each group.
func (s *source) groups() map[string]int {
	out := map[string]int{}
	for _, c := range s.commands {
		g, _, _ := strings.Cut(c.Name, "/")
		out[g]++
	}

	return out
}

// sortedByCount is a map's keys, the highest count first.
func sortedByCount(m map[string]int) []string {
	return slices.SortedFunc(maps.Keys(m), func(a, b string) int {
		if m[a] != m[b] {
			return m[b] - m[a]
		}

		return strings.Compare(a, b)
	})
}

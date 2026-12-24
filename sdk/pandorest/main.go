// Command pandorest generates sdk/devicebuilder with github.com/katbyte/pandorest from the list of socket commands under api-defs, which spec writes
// by reading Device Builder's own source, because the dashboard publishes no document of its API that a client can be made from.
//
// It is run from the repository root, as the make targets do:
//
//	go run ./sdk/pandorest spec ../device-builder   # a checkout of the release -> api-defs/devicebuilder-methods-<release>.json
//	go run ./sdk/pandorest import                   # the list -> api-defs/devicebuilder-<release>/
//	go run ./sdk/pandorest generate                 # the definitions -> sdk/devicebuilder
//	go run ./sdk/pandorest check                    # the definitions match the list, and every command has a method
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/katbyte/esphome-mcp/sdk/pandorest/workarounds"
	"github.com/katbyte/pandorest"
)

func main() {
	// the list is read from the Device Builder source, which pandorest has no part in
	if len(os.Args) > 1 && os.Args[1] == "spec" {
		if err := spec(os.Args[2:], "api-defs", os.Stdout); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, "spec:", err)
			os.Exit(1)
		}

		return
	}

	pandorest.Main(pandorest.Config{Services: workarounds.Services, Workarounds: workarounds.All})
}

// spec reads a checkout of Device Builder, writes the list of methods under dir, and says how much of it the source described.
func spec(args []string, dir string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("name the checkout of Device Builder to read: spec ../device-builder")
	}

	s, err := readSource(args[0], reshaped)
	if err != nil {
		return err
	}

	sh := &shaper{src: s, unread: map[string]int{}}
	methods := s.methods(sh)

	streams, untyped, reads := 0, 0, 0
	for _, c := range s.commands {
		if c.Streams {
			streams++
		}
		if slices.Contains(workarounds.Reads(), c.Name) {
			reads++
		}
		if r := methods[c.Name].Returns[0]; !c.Streams && r.AdditionalProperties == nil && len(r.Properties) == 0 && len(r.AnyOf) == 0 && r.Items == nil && len(r.Enum) == 0 && r.Type != "null" && r.Type != "string" && r.Type != "boolean" {
			untyped++
		}
	}

	_, _ = fmt.Fprintf(out, "Device Builder %s: %d socket commands in %d groups, %d of them only read, %d stream\n", s.release, len(s.commands), len(s.groups()), reads, streams)
	_, _ = fmt.Fprintf(out, "%d answer a value the source does not describe\n", untyped)

	// a read named in reads.go that the source does not have is a name gone stale
	for _, r := range workarounds.Reads() {
		if !slices.ContainsFunc(s.commands, func(c *command) bool { return c.Name == r }) {
			return fmt.Errorf("reads.go names %s, which this release does not have", r)
		}
	}

	file, err := s.write(dir, methods)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "wrote %s\n", file)

	for _, name := range sortedByCount(sh.unread) {
		_, _ = fmt.Fprintf(out, "  not read: %-40s %d\n", name, sh.unread[name])
	}
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for n := range s.clashes {
			if !yield(n) {
				return
			}
		}
	}) {
		_, _ = fmt.Fprintf(out, "  two classes named %s: %v\n", name, s.clashes[name])
	}

	return nil
}

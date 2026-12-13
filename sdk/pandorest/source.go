package main

// source.go reads a checkout of Device Builder: every command it takes over its socket, each a method marked with api_command, and the records,
// enums and type names those commands take and answer. Nothing is run.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/katbyte/pandorest/python"
)

// pkg is the folder of the checkout that holds the dashboard's own code.
const pkg = "esphome_device_builder"

// marker is the decorator that makes a method a socket command.
const marker = "api_command"

// source is what a checkout holds, as far as the commands need it.
type source struct {
	release  string
	classes  map[string]*class
	aliases  map[string]*python.Expr // a type given a name of its own at the top of a file: Platform = Literal[...]
	commands []*command
	clashes  map[string][]string // a class name declared in more than one file, and where
}

// classKind is what a class is to the wire.
type classKind int

const (
	classOther     classKind = iota
	classRecord              // a dataclass, sent as an object of its fields
	classTypedDict           // a TypedDict, sent as the object it is
	classEnum                // a StrEnum or an Enum of texts, sent as its value
)

// class is one class the commands may take or answer.
type class struct {
	Name        string
	Source      string
	Kind        classKind
	Bases       []string
	Fields      []classField
	Values      []string // an enum's values, in the order written
	OmitNone    bool     // a field holding None is left out
	OmitDefault bool     // a field holding its default is left out
	Partial     bool     // a TypedDict whose keys may each be missing
	Reshaped    bool     // the class changes what it is sent as itself, in a __post_serialize__
	configured  bool     // the class says how it is sent itself, rather than its bases saying it
}

// classField is one field a record or TypedDict holds.
type classField struct {
	Name       string
	Type       *python.Expr
	HasDefault bool
}

// command is one socket command as the source declares it.
type command struct {
	Name    string
	Source  string
	Params  []param
	Returns *python.Expr // nil when the method says nothing of its answer
	Streams bool         // it answers with a stream of events rather than one result
}

// param is one argument a command takes by name.
type param struct {
	Name     string
	Type     *python.Expr
	Required bool
}

// handlerOnly are the arguments the socket hands every method itself, which a caller never sends.
var handlerOnly = map[string]bool{"self": true, "client": true, "message_id": true}

// readSource reads every file of the dashboard's code under root, applying fixes to the records that change what they are sent as (reshaped.go).
func readSource(root string, fixes map[string]func(c *class) error) (*source, error) {
	release, err := readRelease(root)
	if err != nil {
		return nil, err
	}

	s := &source{release: release, classes: map[string]*class{}, aliases: map[string]*python.Expr{}, clashes: map[string][]string{}}
	var problems []string
	walk := func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".py") {
			return nil
		}

		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if err := s.readFile(path, filepath.ToSlash(rel)); err != nil {
			problems = append(problems, err.Error())
		}

		return nil
	}
	if err := filepath.WalkDir(filepath.Join(root, pkg), walk); err != nil { //nolint:gosec // G703: the checkout is the one the caller named, read and never written
		return nil, err
	}
	if len(problems) > 0 {
		return nil, errors.New("files not read:\n  " + strings.Join(problems, "\n  "))
	}

	if err := s.reshape(fixes); err != nil {
		return nil, err
	}
	s.inherit()
	slices.SortFunc(s.commands, func(a, b *command) int { return cmp.Compare(a.Name, b.Name) })

	return s, nil
}

// version is the line of pyproject.toml that says the release.
var version = regexp.MustCompile(`(?m)^version\s*=\s*"([^"]+)"`)

// readRelease is the release the checkout is. Device Builder's pyproject.toml says 0.0.0 until its release is built, so the checkout's tag says it,
// and a checkout on no tag is refused: a list of methods is always of a release.
func readRelease(root string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, "pyproject.toml")) //nolint:gosec // G304: the checkout is the one the caller named
	if err != nil {
		return "", fmt.Errorf("not a checkout of Device Builder: %w", err)
	}
	if m := version.FindSubmatch(b); len(m) > 1 && string(m[1]) != "0.0.0" {
		return string(m[1]), nil
	}

	tag, err := exec.CommandContext(context.Background(), "git", "-C", root, "describe", "--tags", "--exact-match").Output() //nolint:gosec // G204: git, on the checkout the caller named
	if err != nil {
		return "", errors.New("the checkout is not at a release: check out a tag, as git checkout 1.28.2")
	}

	return strings.TrimSpace(string(tag)), nil
}

// readFile reads one file's classes, type names and commands.
func (s *source) readFile(path, rel string) error {
	b, err := os.ReadFile(path) //nolint:gosec // G304: a file of the checkout the caller named
	if err != nil {
		return err
	}
	src := string(b)

	stmts, err := python.Parse(src)
	if err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	lines, err := python.Tokenize(src)
	if err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	byLine := map[int]python.Line{}
	for _, l := range lines {
		byLine[l.Number] = l
	}

	// text constants at the top of the file, which an enum may take its values from: RP2 = RP2_CANONICAL_PLATFORM
	consts := map[string]string{}
	for _, st := range stmts {
		if a := typeAlias(st); a != nil {
			s.aliases[st.Name] = a
		}
		if st.Kind == python.StmtAssign && st.Value != nil && st.Value.Kind == python.ExprText {
			consts[st.Name] = st.Value.Text
		}
	}

	defs := map[string]*python.Stmt{}
	for todo := slices.Clone(stmts); len(todo) > 0; {
		st := todo[0]
		todo = append(todo[1:], st.Children()...)
		if st.Kind == python.StmtDef {
			defs[st.Name] = st
		}

		switch st.Kind {
		case python.StmtClass:
			if st.Name == "Config" {
				continue
			}
			s.addClass(readClass(st, byLine[st.Line], rel, consts))
		case python.StmtDef:
			name, ok := commandName(st)
			if !ok {
				continue
			}
			c, err := readCommand(name, byLine[st.Line], fmt.Sprintf("%s:%d", rel, st.Line))
			if err != nil {
				return err
			}
			s.commands = append(s.commands, c)
		default:
		}
	}

	// a few commands are put in the table by hand rather than marked: self.command_handlers["ping"] = self._cmd_ping
	for _, m := range handRegistered.FindAllStringSubmatch(src, -1) {
		st, ok := defs[m[2]]
		if !ok {
			// one assigned from another command's entry, as the alias auth is of auth/login, is the same command again
			continue
		}
		c, err := readCommand(m[1], byLine[st.Line], fmt.Sprintf("%s:%d", rel, st.Line))
		if err != nil {
			return err
		}
		s.commands = append(s.commands, c)
	}

	return nil
}

// handRegistered is a command put in the table by hand, with the method that answers it.
var handRegistered = regexp.MustCompile(`self\.command_handlers\["([^"]+)"\]\s*=\s*self\.(\w+)\b`)

// addClass keeps a class by its name. Two of one name are both noted, since a type named by either could be the other.
func (s *source) addClass(c *class) {
	if old, ok := s.classes[c.Name]; ok {
		if len(s.clashes[c.Name]) == 0 {
			s.clashes[c.Name] = []string{old.Source}
		}
		s.clashes[c.Name] = append(s.clashes[c.Name], c.Source)
		// a record wins over anything else: the commands send records, and the same name is often a small helper elsewhere
		if old.Kind != classOther && c.Kind == classOther {
			return
		}
	}

	s.classes[c.Name] = c
}

// typeAlias is the type a top-level statement names, or nil when it names none: Platform = Literal["esp32", ...], or X: TypeAlias = ...
func typeAlias(st *python.Stmt) *python.Expr {
	switch {
	case st.Kind == python.StmtAnnotated && python.NameOf(st.Annotation) == "TypeAlias" && st.Value != nil:
		return st.Value
	case st.Kind == python.StmtAssign && st.Targets == 1 && st.Value != nil && looksLikeType(st.Value):
		return st.Value
	default:
		return nil
	}
}

// looksLikeType reports whether a value assigned at the top of a file is a type rather than a constant: a Literal, a Union, or two types joined
// with |.
func looksLikeType(e *python.Expr) bool {
	switch e.Kind {
	case python.ExprSubscript:
		n := python.NameOf(e.Of)

		return n == "Literal" || n == "Union" || n == "Optional"
	case python.ExprOr:
		return true
	default:
		return false
	}
}

// readClass reads a class: what kind it is to the wire, its fields or values, and how it is sent.
func readClass(st *python.Stmt, line python.Line, rel string, consts map[string]string) *class {
	c := &class{Name: st.Name, Source: fmt.Sprintf("%s:%d", rel, st.Line)}
	for _, b := range st.Bases {
		c.Bases = append(c.Bases, python.NameOf(b))
	}

	dataclass := false
	for _, d := range st.Decorators {
		if python.NameOf(d) == "dataclass" || d.Kind == python.ExprCall && python.NameOf(d.Of) == "dataclass" {
			dataclass = true
		}
	}

	switch {
	case dataclass:
		c.Kind = classRecord
	case slices.Contains(c.Bases, "TypedDict"):
		c.Kind = classTypedDict
		c.Partial = keywordFalse(line, "total")
	case slices.ContainsFunc(c.Bases, func(b string) bool { return b == "StrEnum" || b == "Enum" }):
		c.Kind = classEnum
	default:
	}

	for _, b := range st.Body {
		switch {
		case b.Kind == python.StmtDef && b.Name == "__post_serialize__":
			c.Reshaped = true
		case b.Kind == python.StmtClass && b.Name == "Config":
			c.readConfig(b)
		case b.Kind == python.StmtAnnotated && c.Kind != classEnum:
			if b.Name == "" || python.NameOf(b.Annotation) == "ClassVar" || b.Annotation.Kind == python.ExprSubscript && python.NameOf(b.Annotation.Of) == "ClassVar" {
				continue
			}
			if neverSent(b.Value) {
				continue
			}
			c.Fields = append(c.Fields, classField{Name: b.Name, Type: b.Annotation, HasDefault: b.Value != nil})
		case b.Kind == python.StmtAssign && c.Kind == classEnum && b.Value != nil:
			v, ok := enumValue(b.Value, consts)
			if !ok {
				// one of auto() or numbers is never sent as text; a command that names it finds it unread rather than wrongly read
				c.Kind, c.Values = classOther, nil

				return c
			}
			c.Values = append(c.Values, v)
		default:
		}
	}

	return c
}

// enumValue is an enum member's value: text, or the name of a text constant written at the top of the same file.
func enumValue(e *python.Expr, consts map[string]string) (string, bool) {
	switch e.Kind {
	case python.ExprText:
		return e.Text, true
	case python.ExprName:
		v, ok := consts[python.NameOf(e)]

		return v, ok
	default:
		return "", false
	}
}

// neverSent reports whether a field is kept out of what its record is sent as: field(metadata={"serialize": "omit"}).
func neverSent(value *python.Expr) bool {
	if value == nil || value.Kind != python.ExprCall || python.NameOf(value.Of) != "field" {
		return false
	}
	for _, k := range value.Keywords {
		if k.Name != "metadata" || k.Value == nil || k.Value.Kind != python.ExprDict {
			continue
		}
		for _, pair := range k.Value.Inside {
			if pair.Kind == python.ExprPair && len(pair.Parts) == 2 && pair.Parts[0].Text == "serialize" && pair.Parts[1].Text == "omit" {
				return true
			}
		}
	}

	return false
}

// readConfig reads a record's own Config: whether fields holding None, or their default, are left out of what is sent.
func (c *class) readConfig(st *python.Stmt) {
	for _, b := range st.Body {
		if b.Kind != python.StmtAssign || b.Value == nil {
			continue
		}
		switch b.Name {
		case "omit_none":
			c.OmitNone, c.configured = b.Value.Truthy, true
		case "omit_default":
			c.OmitDefault, c.configured = b.Value.Truthy, true
		default:
		}
	}
}

// keywordFalse reports whether a class line passes a keyword as False, as class X(TypedDict, total=False) does. The parser keeps a class's bases
// and not its keywords, so they are read from the line's tokens.
func keywordFalse(line python.Line, name string) bool {
	t := line.Tokens
	for i := 0; i+2 < len(t); i++ {
		if t[i].Text == name && t[i+1].Text == "=" {
			return t[i+2].Text == "False"
		}
	}

	return false
}

// inherit gives each record its bases' fields ahead of its own, and its bases' way of being sent unless it says its own.
func (s *source) inherit() {
	done := map[string]bool{}
	var visit func(c *class)
	visit = func(c *class) {
		if done[c.Name] {
			return
		}
		done[c.Name] = true

		var inherited []classField
		for _, b := range c.Bases {
			base, ok := s.classes[b]
			if !ok {
				continue
			}
			visit(base)
			inherited = append(inherited, base.Fields...)
			if !c.configured {
				c.OmitNone, c.OmitDefault = c.OmitNone || base.OmitNone, c.OmitDefault || base.OmitDefault
			}
			if c.Kind == classOther && base.Kind != classOther {
				c.Kind = base.Kind
			}
		}

		// a field a class declares again replaces its base's, where the base had it
		own := map[string]bool{}
		for _, f := range c.Fields {
			own[f.Name] = true
		}
		inherited = slices.DeleteFunc(inherited, func(f classField) bool { return own[f.Name] })
		c.Fields = append(inherited, c.Fields...)
	}

	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for n := range s.classes {
			if !yield(n) {
				return
			}
		}
	}) {
		visit(s.classes[name])
	}
}

// commandName is the command a method answers, from its api_command decorator.
func commandName(st *python.Stmt) (string, bool) {
	for _, d := range st.Decorators {
		if d.Kind == python.ExprCall && python.NameOf(d.Of) == marker && len(d.Parts) > 0 && d.Parts[0].Kind == python.ExprText {
			return d.Parts[0].Text, true
		}
	}

	return "", false
}

// readCommand reads a command's arguments and answer from its method's signature, which the parser steps over, so it is read from the tokens.
func readCommand(name string, line python.Line, where string) (*command, error) {
	words := line.Tokens
	if len(words) > 0 && words[0].Text == "async" {
		words = words[1:]
	}
	if len(words) < 3 || words[0].Text != "def" || words[2].Text != "(" {
		return nil, fmt.Errorf("%s: %s is not on a method", where, name)
	}

	open := words[2:]
	end := python.Closing(open)
	if end < 0 {
		return nil, fmt.Errorf("%s: %s: the signature does not close", where, name)
	}

	c := &command{Name: name, Source: where}
	for _, arg := range splitTopLevel(open[1:end]) {
		p, skip, err := readParam(arg, line.Number)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", where, name, err)
		}
		// a handler sends events under the id its command came with; one that takes only the connection (sign-in, stop) answers once
		if p.Name == "message_id" {
			c.Streams = true
		}
		if skip {
			continue
		}
		c.Params = append(c.Params, p)
	}

	// what follows the signature: -> Answer:
	rest := open[end+1:]
	if len(rest) > 2 && rest[0].Text == "->" {
		colon := len(rest) - 1
		for colon > 0 && rest[colon].Text != ":" {
			colon--
		}
		ret, err := python.ParseTokens(rest[1:colon], line.Number)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: its answer: %w", where, name, err)
		}
		c.Returns = ret
	}

	return c, nil
}

// readParam reads one argument of a signature. skip is true for one a caller never sends: self, what the socket hands the method, a bare *
// that starts the keyword-only arguments, *args and **kwargs.
func readParam(words []python.Token, line int) (param, bool, error) {
	if len(words) == 0 || words[0].Text == "*" || words[0].Text == "**" || words[0].Text == "/" {
		return param{}, true, nil
	}
	if words[0].Kind != python.TokenName {
		return param{}, false, fmt.Errorf("an argument that does not start with its name: %s", words[0].Text)
	}

	p := param{Name: words[0].Text, Required: true}
	rest := words[1:]
	if eq := slices.IndexFunc(rest, func(t python.Token) bool { return t.Text == "=" }); eq >= 0 {
		p.Required, rest = false, rest[:eq]
	}
	if len(rest) > 1 && rest[0].Text == ":" {
		t, err := python.ParseTokens(rest[1:], line)
		if err != nil {
			return param{}, false, fmt.Errorf("%s: %w", p.Name, err)
		}
		p.Type = t
	}

	return p, handlerOnly[p.Name], nil
}

// splitTopLevel splits a signature's tokens at the commas not inside a bracket.
func splitTopLevel(words []python.Token) [][]python.Token {
	var out [][]python.Token
	depth, start := 0, 0
	for i, w := range words {
		switch w.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case ",":
			if depth == 0 {
				out = append(out, words[start:i])
				start = i + 1
			}
		default:
		}
	}
	if start < len(words) {
		out = append(out, words[start:])
	}

	return out
}

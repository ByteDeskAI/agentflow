package harness

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/Helms-AI/agentflow/internal/harness/harnessdef"
)

// A shared harness file is one person's harness definition, given to another
// (ADR "Phase 10B harness sharing"). Whoever wrote it chooses a program and
// its arguments, so it is hostile input: it is held to the rules of a
// plugin's harness (R23) and may say nothing about sign-in, credentials or
// configuration variables.

// ShareVersion is the format's version, the file's agentflow_harness.
const ShareVersion = 1

// MaxShareBytes is the largest shared file agentflow reads.
const MaxShareBytes = 16 << 10

// Codes of a ShareProblem besides harnessdef's.
const (
	CodeShareField = "share_field" // a field a shared file may not set
	CodeShareArgs  = "share_args"  // Export: an argument a later add refuses
)

// ErrExportAbsolute: an export would name the person's folders (R24).
var ErrExportAbsolute = errors.New("the command is an absolute path, which would name your folders")

// ShareFile is a shared harness file: an ID and the fields of its definition
// that can be shared. A field added to harnessdef.Definition is not shared
// until it is added here.
type ShareFile struct {
	Version      int             `yaml:"agentflow_harness" json:"agentflow_harness"`
	ID           string          `yaml:"id" json:"id"`
	Name         string          `yaml:"name,omitempty" json:"name,omitempty"`
	Kind         harnessdef.Kind `yaml:"kind,omitempty" json:"kind,omitempty"`
	Command      string          `yaml:"command,omitempty" json:"command,omitempty"`
	Args         []string        `yaml:"args,omitempty,flow" json:"args,omitempty"`
	VersionArgs  []string        `yaml:"version_args,omitempty,flow" json:"version_args,omitempty"`
	NoVersion    bool            `yaml:"no_version,omitempty" json:"no_version,omitempty"`
	BaseName     string          `yaml:"base_name,omitempty" json:"base_name,omitempty"`
	BaseCommands []string        `yaml:"base_commands,omitempty,flow" json:"base_commands,omitempty"`
	MinVersion   string          `yaml:"min_version,omitempty" json:"min_version,omitempty"`
}

// shareKeys are the keys of ShareFile.
var shareKeys = map[string]bool{
	"agentflow_harness": true, "id": true, "name": true, "kind": true, "command": true, "args": true,
	"version_args": true, "no_version": true, "base_name": true, "base_commands": true, "min_version": true,
}

// ShareProblem is one reason a file is not added, or one warning of an
// export. Message is agentflow's own text.
type ShareProblem struct {
	Code    string `json:"code"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

// Definition is the definition the file gives.
func (f ShareFile) Definition() harnessdef.Definition {
	return harnessdef.Definition{
		Name: f.Name, Kind: f.Kind, Command: f.Command, Args: f.Args, VersionArgs: f.VersionArgs,
		NoVersion: f.NoVersion, BaseName: f.BaseName, BaseCommands: f.BaseCommands, MinVersion: f.MinVersion,
	}
}

// YAML is the file's text.
func (f ShareFile) YAML() ([]byte, error) { return yaml.Marshal(f) }

// ParseShare reads a shared file. The error is a file that is not the format
// at all: too large, not one strict YAML mapping, or with a key the format
// does not have. The problems are what R23 refuses in a file that is the
// format: an ID that taken says some layer defines (id_taken), a sign-in,
// credential or configuration variable field (share_field), no command, a
// name or base_name with a character a reader cannot see, and the first
// problem harnessdef.Validate gives at the plugin layer for the
// definition without the refused fields. A file with a problem must not be
// added.
func ParseShare(data []byte, taken func(id string) bool) (ShareFile, []ShareProblem, error) {
	var f ShareFile
	top, err := shareMapping(data)
	if err != nil {
		return f, nil, err
	}
	var refused []string
	var kept []*yaml.Node
	seen := map[string]bool{}
	for i := 0; i+1 < len(top.Content); i += 2 {
		key, value := top.Content[i], top.Content[i+1]
		name := harnessdef.CleanText(key.Value, harnessdef.MaxIDLen)
		signIn := strings.HasPrefix(key.Value, "status_") || key.Value == "credential_env" || key.Value == "config_env"
		switch {
		case key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str":
			return f, nil, fmt.Errorf("line %d: a key is not plain text", key.Line)
		case seen[key.Value]:
			return f, nil, fmt.Errorf("line %d: the key %q is there twice", key.Line, name)
		case shareKeys[key.Value]:
			kept = append(kept, key, value)
		case signIn:
			refused = append(refused, name)
		default:
			return f, nil, fmt.Errorf("line %d: %q is not a key of a shared harness file", key.Line, name)
		}
		seen[key.Value] = true
	}
	top.Content = kept
	if err := top.Decode(&f); err != nil {
		return ShareFile{}, nil, fmt.Errorf("a value has the wrong type: %s", harnessdef.CleanText(err.Error(), 200))
	}
	if f.Version != ShareVersion {
		return ShareFile{}, nil, fmt.Errorf("agentflow_harness must be %d", ShareVersion)
	}

	problems := []ShareProblem{}
	if harnessdef.SafeID(f.ID) == f.ID && taken(f.ID) {
		problems = append(problems, ShareProblem{Code: harnessdef.CodeIDTaken, Field: "id",
			Message: "a harness already has this ID; give the file a new one"})
	}
	for _, name := range refused {
		problems = append(problems, ShareProblem{Code: CodeShareField, Field: name,
			Message: "a shared file may not set a sign-in, credential or configuration variable field"})
	}
	if f.Command == "" {
		problems = append(problems, ShareProblem{Code: harnessdef.CodeCommand, Field: "command",
			Message: "a shared file must name its command"})
	}
	var invalid *harnessdef.ValidationError
	if err := harnessdef.Validate(f.ID, f.Definition(), harnessdef.LayerPlugin); errors.As(err, &invalid) {
		problems = append(problems, ShareProblem{Code: invalid.Code, Field: invalid.Field, Message: invalid.Message})
	} else if err != nil {
		return ShareFile{}, nil, err
	}
	for _, hidden := range hiddenNames(f.Name, f.BaseName, "may hold no hidden or non-printing character") {
		if !slices.ContainsFunc(problems, func(p ShareProblem) bool { return p.Field == hidden.Field }) {
			problems = append(problems, hidden)
		}
	}
	return f, problems, nil
}

// hidden reports whether r shows as nothing, or as something it is not: a
// character that is not graphic, a formatting character, a variation
// selector or another one ignored by default, or a space other than U+0020.
func hidden(r rune) bool {
	return !unicode.IsGraphic(r) || unicode.Is(unicode.Zs, r) && r != ' ' ||
		unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// hiddenNames is a problem for each of name and base_name that holds a
// hidden character: they are what a person reads to tell harnesses apart.
func hiddenNames(name, baseName, message string) []ShareProblem {
	var out []ShareProblem
	for _, v := range []struct{ field, value string }{{"name", name}, {"base_name", baseName}} {
		if strings.ContainsFunc(v.value, hidden) {
			out = append(out, ShareProblem{Code: harnessdef.CodeName, Field: v.field, Message: message})
		}
	}
	return out
}

// Exportable are the definitions detection composes for home, with no ID
// left out, so one that is switched off is there too. As in detection,
// personal overrides and plugin harnesses count only when home and its
// config.yml pass the checks; the problems say why they do not.
func Exportable(home string) ([]Layered, []Problem, error) {
	d := New(Options{Home: home}).(*detector)
	st, problems := d.settings()
	if st.user != nil {
		user := *st.user
		user.AI.Harnesses.Disabled = nil
		st.user = &user
	}
	defs, err := d.layers(st)
	return defs, problems, err
}

// shareMapping is data as its one YAML mapping, with no anchor or alias.
func shareMapping(data []byte) (*yaml.Node, error) {
	if len(data) > MaxShareBytes {
		return nil, fmt.Errorf("the file is larger than %d KiB", MaxShareBytes>>10)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc, next yaml.Node
	switch err := dec.Decode(&doc); {
	case errors.Is(err, io.EOF):
		return nil, errors.New("the file is empty")
	case err != nil:
		return nil, fmt.Errorf("not YAML: %s", harnessdef.CleanText(err.Error(), 200))
	}
	if err := dec.Decode(&next); !errors.Is(err, io.EOF) {
		return nil, errors.New("the file holds more than one YAML document")
	}
	if anchored(&doc) {
		return nil, errors.New("YAML anchors and aliases are not allowed")
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the file is not a list of keys and values")
	}
	return doc.Content[0], nil
}

func anchored(n *yaml.Node) bool {
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return true
	}
	for _, c := range n.Content {
		if anchored(c) {
			return true
		}
	}
	return false
}

// Export is the shared file of the harness id with the layered definition d:
// no sign-in field, and never an absolute command (ErrExportAbsolute, R24).
// The warnings name what ParseShare would refuse: a name with a hidden
// character, and arguments such as one that names a file or a host. The
// caller refuses an argument that holds a path or a credential.
func Export(id string, d harnessdef.Definition) (ShareFile, []ShareProblem, error) {
	if d.Command != "" && !harnessdef.ValidCommandName(d.Command) {
		return ShareFile{}, nil, ErrExportAbsolute
	}
	f := ShareFile{
		Version: ShareVersion, ID: id, Name: d.Name, Kind: d.Kind, Command: d.Command, Args: d.Args,
		VersionArgs: d.VersionArgs, NoVersion: d.NoVersion, BaseName: d.BaseName, BaseCommands: d.BaseCommands,
		MinVersion: d.MinVersion,
	}
	warnings := hiddenNames(d.Name, d.BaseName, "holds a hidden or non-printing character, so ai harnesses add refuses this file")
	for _, list := range []struct {
		field string
		args  []string
	}{{"args", d.Args}, {"version_args", d.VersionArgs}} {
		for _, a := range list.args {
			if harnessdef.PluginArgRefused(a) {
				warnings = append(warnings, ShareProblem{Code: CodeShareArgs, Field: list.field,
					Message: fmt.Sprintf("%q is not a plain word or flag, so ai harnesses add refuses this file", harnessdef.CleanText(a, harnessdef.MaxArgLen))})
			}
		}
	}
	return f, warnings, nil
}

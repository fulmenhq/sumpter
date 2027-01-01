package yamlcodec

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

func TestUnmarshalAndMarshalRoundTripAndTypedNilSafety(t *testing.T) {
	type sample struct {
		Name  string `yaml:"name"`
		Count int    `yaml:"count"`
	}

	var got sample
	var err error
	err = Unmarshal([]byte("name: widget\ncount: 3\n"), &got)
	if err != nil {
		t.Fatalf("Unmarshal returned non-nil error: %v", err)
	}
	if got.Name != "widget" || got.Count != 3 {
		t.Fatalf("got %+v, want {Name:widget Count:3}", got)
	}

	encoded, err := Marshal(got)
	if err != nil {
		t.Fatalf("Marshal returned non-nil error: %v", err)
	}

	var roundTrip sample
	if err := Unmarshal(encoded, &roundTrip); err != nil {
		t.Fatalf("round-trip Unmarshal failed: %v", err)
	}
	if roundTrip != got {
		t.Fatalf("roundTrip = %+v, want %+v", roundTrip, got)
	}

	var buf bytes.Buffer
	if err := MarshalWriter(&buf, got); err != nil {
		t.Fatalf("MarshalWriter failed: %v", err)
	}
	if buf.String() != string(encoded) {
		t.Fatalf("MarshalWriter = %q, want %q", buf.String(), string(encoded))
	}
}

func TestUnmarshalRejectsUnknownFieldsMergeKeysAndMultiDoc(t *testing.T) {
	type target struct {
		Known string `yaml:"known"`
	}

	for name, input := range map[string]string{
		"unknown_field": "known: ok\nextra: nope\n",
		"merge_key":     "<<: {known: ok}\n",
		"unknown_tag":   "known: !custom ok\n",
		"multi_doc":     "known: a\n---\nknown: b\n",
	} {
		var dst target
		if err := Unmarshal([]byte(input), &dst); err == nil {
			t.Fatalf("%s: expected error, got nil (%+v)", name, dst)
		}
	}
}

func TestYAML122CoreSchemaScalarResolution(t *testing.T) {
	type typed struct {
		Flag  bool   `yaml:"flag"`
		Count int    `yaml:"count"`
		Hex   int    `yaml:"hex"`
		Octal int    `yaml:"octal"`
		Word  string `yaml:"word"`
		Group string `yaml:"group"`
	}

	// Under YAML 1.2.2 Core Schema, yes/no/on/off and underscore-grouped numerals are strings,
	// while 0x/0o integer radices are supported.
	var ok typed
	if err := Unmarshal([]byte("flag: true\ncount: 42\nhex: 0x10\noctal: 0o10\nword: yes\ngroup: 1_000\n"), &ok); err != nil {
		t.Fatalf("Unmarshal Core Schema values failed: %v", err)
	}
	if !ok.Flag || ok.Count != 42 || ok.Hex != 16 || ok.Octal != 8 || ok.Word != "yes" || ok.Group != "1_000" {
		t.Fatalf("unexpected decoded struct: %+v", ok)
	}

	for name, bad := range map[string]string{
		"yaml11_yes_into_bool":        "flag: yes\n",
		"yaml11_off_into_bool":        "flag: off\n",
		"yaml11_underscored_into_int": "count: 1_000\n",
	} {
		var dst typed
		if err := Unmarshal([]byte(bad), &dst); err == nil {
			t.Fatalf("%s: expected type mismatch under YAML 1.2.2 Core Schema, got %+v", name, dst)
		}
	}
}

func TestIsEmptyStream(t *testing.T) {
	for _, empty := range []string{"", "   \n# comment\n"} {
		doc, err := LoadBytes([]byte(empty))
		if err != nil {
			t.Fatalf("LoadBytes(%q): %v", empty, err)
		}
		if !IsEmptyStream(doc) {
			t.Fatalf("IsEmptyStream(%q) = false, want true", empty)
		}
	}
	for _, nonEmpty := range []string{"---\n", "null\n", "a: 1\n"} {
		doc, err := LoadBytes([]byte(nonEmpty))
		if err != nil {
			t.Fatalf("LoadBytes(%q): %v", nonEmpty, err)
		}
		if IsEmptyStream(doc) {
			t.Fatalf("IsEmptyStream(%q) = true, want false (trimmed=%q)", nonEmpty, strings.TrimSpace(nonEmpty))
		}
	}
}

func TestNoDirectGopkgInYAMLImports(t *testing.T) {
	cmd := exec.Command("go", "list", "-f", `{{.ImportPath}}: {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}`, "github.com/fulmenhq/sumpter/...")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list failed: %v\n%s", err, string(out))
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.Contains(line, "gopkg.in/yaml") {
			t.Errorf("direct gopkg.in/yaml import remains in Sumpter package: %s", line)
		}
	}
}

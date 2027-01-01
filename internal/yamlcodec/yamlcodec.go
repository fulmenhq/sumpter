// Package yamlcodec wraps github.com/3leaps/yamlprims/yaml with standard Go
// error return types (preventing typed-nil *yaml.Error interface pitfalls) and
// Sumpter's YAML 1.2.2 Core Schema loading and emission defaults.
package yamlcodec

import (
	"io"

	"github.com/3leaps/yamlprims/yaml"
)

// DefaultLoadOptions returns Sumpter's default YAML 1.2.2 Core Schema load
// options (merge keys rejected, unknown tags rejected, normative resource budgets).
func DefaultLoadOptions() yaml.Options {
	opts := yaml.DefaultOptions()
	opts.MergeKeys = yaml.MergeKeysReject
	opts.UnknownTags = yaml.UnknownTagsReject
	return opts
}

// IsEmptyStream reports whether doc came from an empty or comment-only YAML
// stream with no explicit document-start marker ("---").
func IsEmptyStream(doc yaml.Document) bool {
	if doc.ExplicitStart() {
		return false
	}
	root := doc.IntoRoot()
	if !root.Value().IsNull() {
		return false
	}
	span, ok := root.Span()
	return ok && span.Start.ByteOffset == span.End.ByteOffset
}

// LoadBytes loads a single YAML 1.2.2 Core Schema document from data.
func LoadBytes(data []byte) (yaml.Document, error) {
	doc, yerr := yaml.LoadBytes(data, DefaultLoadOptions())
	if yerr != nil {
		return yaml.Document{}, yerr
	}
	return doc, nil
}

// LoadAllBytes loads all YAML 1.2.2 Core Schema documents in data.
func LoadAllBytes(data []byte) ([]yaml.Document, error) {
	docs, yerr := yaml.LoadAllBytes(data, DefaultLoadOptions())
	if yerr != nil {
		return nil, yerr
	}
	return docs, nil
}

// Unmarshal parses a single YAML 1.2.2 Core Schema document from data into the
// non-nil pointer v, rejecting unknown struct fields, merge keys, and non-Core tags.
func Unmarshal(data []byte, v any) error {
	if yerr := yaml.UnmarshalWith(data, v, DefaultLoadOptions()); yerr != nil {
		return yerr
	}
	return nil
}

// UnmarshalNode unmarshals a loaded yaml.Node into the non-nil pointer v.
func UnmarshalNode(node yaml.Node, v any) error {
	if yerr := yaml.UnmarshalNodeWith(node, v, DefaultLoadOptions()); yerr != nil {
		return yerr
	}
	return nil
}

// Marshal serializes v into canonical YAML 1.2.2 Core Schema UTF-8 bytes.
func Marshal(v any) ([]byte, error) {
	out, yerr := yaml.Marshal(v)
	if yerr != nil {
		return nil, yerr
	}
	return []byte(out), nil
}

// MarshalWriter serializes v into canonical YAML 1.2.2 Core Schema text and writes it to w.
func MarshalWriter(w io.Writer, v any) error {
	if yerr := yaml.MarshalWriter(w, v); yerr != nil {
		return yerr
	}
	return nil
}

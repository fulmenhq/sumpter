package recipes

import (
	"fmt"
	"strings"

	"github.com/3leaps/yamlprims/yaml"
	"github.com/fulmenhq/sumpter/internal/yamlcodec"
)

// ParamValue is a recipe parameter value: either a scalar string or a list of
// strings. Exactly one form is set.
//
// A list value carries set-membership / leading-prefix reference data that an
// operator overrides at run time (`--parameter k='["a","b"]'`) and that DSL
// `expression:` helpers read as an ordinary bare-identifier variable. The type is
// deliberately closed to string-or-[]string in this slice: numbers, booleans,
// objects, nested arrays, and mixed arrays are rejected at the parse boundary, not
// silently stringified.
type ParamValue struct {
	isList bool
	scalar string
	list   []string
}

// ScalarParam builds a scalar (string) parameter value.
func ScalarParam(s string) ParamValue { return ParamValue{scalar: s} }

// ListParam builds a list (string slice) parameter value, copying the input.
func ListParam(items []string) ParamValue {
	return ParamValue{isList: true, list: append([]string(nil), items...)}
}

// IsList reports whether the value is a list (vs a scalar string).
func (p ParamValue) IsList() bool { return p.isList }

// Scalar returns the scalar string (empty for a list value).
func (p ParamValue) Scalar() string { return p.scalar }

// List returns a copy of the list members (nil for a scalar value).
func (p ParamValue) List() []string {
	if !p.isList {
		return nil
	}
	return append([]string(nil), p.list...)
}

// IsEmpty reports whether the value counts as "not provided" for
// parameters_required. A scalar is empty when it trims to "". A list — even an
// empty list — counts as provided (an explicit empty set is a meaningful run
// input, distinct from an absent parameter).
func (p ParamValue) IsEmpty() bool {
	if p.isList {
		return false
	}
	return strings.TrimSpace(p.scalar) == ""
}

// AsScope returns the value as it enters DSL/record scope and output emission: the
// scalar string, or a fresh []string copy for a list. The copy keeps the scope's
// list independent of the stored value (callers must not mutate the parameter).
func (p ParamValue) AsScope() interface{} {
	if p.isList {
		// A non-nil slice (even for an empty list) so the value serialises as a JSON
		// array `[]`, not `null` — an empty-list parameter is an explicit empty set,
		// and it must validate against an array-typed output schema.
		out := make([]string, len(p.list))
		copy(out, p.list)
		return out
	}
	return p.scalar
}

// DecodeParamValueNode decodes a recipe `defaults.parameters.<key>` YAML node.
// A string (or empty null) scalar becomes a scalar string; a YAML sequence
// becomes a strict list of non-empty strings. Non-string members, empty members,
// and nested/mapping values are rejected loudly rather than coerced.
func DecodeParamValueNode(node yaml.Node) (ParamValue, error) {
	v := node.Value()
	switch v.Kind() {
	case yaml.ValueKindString:
		s, _ := v.AsStr()
		return ScalarParam(s), nil
	case yaml.ValueKindNull:
		return ScalarParam(""), nil
	case yaml.ValueKindSequence:
		items, _ := v.AsSequence()
		list := make([]string, 0, len(items))
		for i, item := range items {
			if item.Value().Kind() != yaml.ValueKindString {
				return ParamValue{}, fmt.Errorf("parameter list member %d must be a string (got %s); numbers, booleans, and nested values are not allowed", i, paramNodeTypeLabel(item))
			}
			s, _ := item.Value().AsStr()
			if s == "" {
				return ParamValue{}, fmt.Errorf("parameter list member %d is an empty string; empty members are not allowed (an empty prefix would match everything)", i)
			}
			list = append(list, s)
		}
		return ListParam(list), nil
	default:
		return ParamValue{}, fmt.Errorf("parameter value must be a string or a list of strings (got %s)", paramNodeTypeLabel(node))
	}
}

// DecodeParamValueMap converts a YAML node map into a validated ParamValue map.
func DecodeParamValueMap(raw map[string]yaml.Node) (map[string]ParamValue, error) {
	if raw == nil {
		return nil, nil
	}
	out := make(map[string]ParamValue, len(raw))
	for k, node := range raw {
		pv, err := DecodeParamValueNode(node)
		if err != nil {
			return nil, fmt.Errorf("parameter %q: %w", k, err)
		}
		out[k] = pv
	}
	return out, nil
}

// UnmarshalParamValuesYAML decodes a YAML mapping of parameter names to ParamValue values.
func UnmarshalParamValuesYAML(data []byte) (map[string]ParamValue, error) {
	var raw map[string]yaml.Node
	if err := yamlcodec.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return DecodeParamValueMap(raw)
}

// ParamValueToYAMLNode converts p into a synthetic yaml.Node for YAML serialization.
func ParamValueToYAMLNode(p ParamValue) yaml.Node {
	if p.isList {
		items := make([]yaml.Node, len(p.list))
		for i, s := range p.list {
			items[i] = yaml.NewSyntheticNode(yaml.StringValue(s))
		}
		return yaml.NewSyntheticNode(yaml.SequenceValue(items))
	}
	return yaml.NewSyntheticNode(yaml.StringValue(p.scalar))
}

// ParamValuesToYAMLNodes converts a ParamValue map into synthetic yaml.Node values.
func ParamValuesToYAMLNodes(params map[string]ParamValue) map[string]yaml.Node {
	if len(params) == 0 {
		return nil
	}
	out := make(map[string]yaml.Node, len(params))
	for k, v := range params {
		out[k] = ParamValueToYAMLNode(v)
	}
	return out
}

func paramNodeTypeLabel(node yaml.Node) string {
	switch node.Value().Kind() {
	case yaml.ValueKindSequence:
		return "a nested list"
	case yaml.ValueKindMapping:
		return "a mapping"
	case yaml.ValueKindInt:
		return "!!int"
	case yaml.ValueKindFloat:
		return "!!float"
	case yaml.ValueKindBool:
		return "!!bool"
	case yaml.ValueKindNull:
		return "!!null"
	default:
		return node.Value().KindName()
	}
}

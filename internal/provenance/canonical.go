package provenance

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"

	"github.com/3leaps/canonprims/canon"
	"github.com/3leaps/yamlprims/yaml"
	"golang.org/x/text/unicode/norm"
)

const (
	hashPrefix             = "sha256:"
	recipeHashGlue         = "\n---\n"
	defaultProvenanceBytes = 16 << 20
	maxProvenanceYAMLDepth = 255
)

// recipeJCSLimits leaves canonprims' resource limits open: recipe assets are
// already parsed and bounded by the YAML layer, and recipe hashes must not
// change acceptance for assets that hashed before.
var recipeJCSLimits = canon.Limits{
	MaxBytes:         math.MaxInt,
	MaxDepth:         math.MaxInt,
	MaxObjectMembers: math.MaxInt,
	MaxStringBytes:   math.MaxInt,
}

// CanonicalizeYAML parses a single YAML document via yamlprims, rejects YAML
// aliases and merge keys, normalizes string keys and values to Unicode NFC,
// projects to RFC 7493 I-JSON, and returns RFC 8785 JCS bytes via canonprims.
func CanonicalizeYAML(data []byte) ([]byte, error) {
	opts := provenanceYAMLOptions(len(data))
	doc, yerr := yaml.LoadBytes(data, opts)
	if yerr != nil {
		if yerr.Kind == yaml.ErrorKindLimitExceeded && yerr.Detail.Limit == yaml.LimitMaxAliasEvents {
			return nil, fmt.Errorf("YAML aliases are not supported in canonical provenance input")
		}
		return nil, fmt.Errorf("parse YAML: %w", yerr)
	}

	root := doc.IntoRoot()
	if !doc.ExplicitStart() && root.Value().IsNull() {
		if span, ok := root.Span(); ok && span.Start.ByteOffset == span.End.ByteOffset {
			return nil, errors.New("YAML document is empty")
		}
	}

	normalized, err := normalizeProvenanceNode(root)
	if err != nil {
		return nil, err
	}

	ijsonOpts := opts
	ijsonOpts.UnknownTags = yaml.UnknownTagsReject
	jsonText, yerr := yaml.EncodeIJSONWith(normalized, ijsonOpts)
	if yerr != nil {
		return nil, fmt.Errorf("project normalized YAML to I-JSON: %w", yerr)
	}

	canonical, err := canon.Canonicalize(canon.JCS, []byte(jsonText), recipeJCSLimits)
	if err != nil {
		return nil, fmt.Errorf("canonicalize JSON using RFC 8785 JCS: %w", err)
	}
	return canonical, nil
}

// RecipeContentHash returns the ADR-0006 recipe content hash over raw
// behavior-bearing recipe asset bytes. The manifest is intentionally out of
// scope; callers pass recipe version and ownership metadata separately.
func RecipeContentHash(signatureYAML, extractYAML []byte, applicabilityYAML ...[]byte) (string, error) {
	signatureCanonical, err := CanonicalizeYAML(signatureYAML)
	if err != nil {
		return "", fmt.Errorf("canonicalize signature YAML: %w", err)
	}
	extractCanonical, err := CanonicalizeYAML(extractYAML)
	if err != nil {
		return "", fmt.Errorf("canonicalize extract YAML: %w", err)
	}

	h := sha256.New()
	_, _ = h.Write(signatureCanonical)
	_, _ = h.Write([]byte(recipeHashGlue))
	_, _ = h.Write(extractCanonical)
	for _, asset := range applicabilityYAML {
		if len(asset) == 0 {
			continue
		}
		assetCanonical, err := CanonicalizeYAML(asset)
		if err != nil {
			return "", fmt.Errorf("canonicalize applicability YAML: %w", err)
		}
		_, _ = h.Write([]byte(recipeHashGlue))
		_, _ = h.Write(assetCanonical)
	}

	return hashPrefix + hex.EncodeToString(h.Sum(nil)), nil
}

func provenanceYAMLOptions(inputLen int) yaml.Options {
	base := max(inputLen, defaultProvenanceBytes)
	ownedBytes := satMulProvenance(base, 8)
	scalarBytes := min(satMulProvenance(base, 2), ownedBytes)

	opts := yaml.DefaultOptions()
	opts.MergeKeys = yaml.MergeKeysReject
	opts.UnknownTags = yaml.UnknownTagsPreserve
	opts.Limits = yaml.Limits{
		MaxInputBytes:     satAddProvenance(base, 1),
		MaxDepth:          maxProvenanceYAMLDepth,
		MaxNodes:          max(2_000_000, satAddProvenance(inputLen, 1)),
		MaxExpandedNodes:  max(2_000_000, satAddProvenance(inputLen, 1)),
		MaxAliasEvents:    1,
		MaxOwnedBytes:     ownedBytes,
		MaxScalarBytes:    scalarBytes,
		MaxKeyBytes:       scalarBytes,
		MaxMappingEntries: max(1_000_000, inputLen/2+1),
		MaxDocuments:      1,
		MaxOutputBytes:    ownedBytes,
		MaxWarnings:       1_000,
	}
	return opts
}

func normalizeProvenanceNode(n yaml.Node) (yaml.Node, error) {
	for {
		if via := n.Via(); via != nil && via.Kind == yaml.ViaKindAlias {
			return yaml.Node{}, fmt.Errorf("YAML aliases are not supported in canonical provenance input")
		}
		if t, ok := n.Value().AsTagged(); ok && t != nil {
			inner := t.Value()
			if inner == nil {
				return yaml.NewSyntheticNode(yaml.NullValue()), nil
			}
			n = *inner
			continue
		}
		break
	}

	v := n.Value()
	switch v.Kind() {
	case yaml.ValueKindNull, yaml.ValueKindBool, yaml.ValueKindInt, yaml.ValueKindFloat:
		return yaml.NewSyntheticNode(v), nil
	case yaml.ValueKindString:
		s, _ := v.AsStr()
		return yaml.NewSyntheticNode(yaml.StringValue(norm.NFC.String(s))), nil
	case yaml.ValueKindSequence:
		items, _ := v.AsSequence()
		out := make([]yaml.Node, len(items))
		for i := range items {
			normItem, err := normalizeProvenanceNode(items[i])
			if err != nil {
				return yaml.Node{}, err
			}
			out[i] = normItem
		}
		return yaml.NewSyntheticNode(yaml.SequenceValue(out)), nil
	case yaml.ValueKindMapping:
		m, _ := v.AsMapping()
		entries := m.Entries()
		outMap := yaml.NewMappingWithCapacity(len(entries))
		for i := range entries {
			keyStr, err := normalizeProvenanceKey(entries[i].Key)
			if err != nil {
				return yaml.Node{}, err
			}
			normVal, err := normalizeProvenanceNode(entries[i].Value)
			if err != nil {
				return yaml.Node{}, err
			}
			if insErr := outMap.InsertNew(yaml.NewSyntheticNode(yaml.StringValue(keyStr)), normVal); insErr != nil {
				return yaml.Node{}, fmt.Errorf("duplicate YAML mapping key after NFC normalization: %q", keyStr)
			}
		}
		return yaml.NewSyntheticNode(yaml.MappingValue(outMap)), nil
	default:
		return yaml.Node{}, fmt.Errorf("unsupported YAML value kind %s", v.KindName())
	}
}

func normalizeProvenanceKey(k yaml.Node) (string, error) {
	for {
		if via := k.Via(); via != nil && via.Kind == yaml.ViaKindAlias {
			return "", fmt.Errorf("YAML aliases are not supported in canonical provenance input")
		}
		if t, ok := k.Value().AsTagged(); ok && t != nil {
			inner := t.Value()
			if inner == nil {
				return "", fmt.Errorf("YAML mapping keys must be scalar strings")
			}
			k = *inner
			continue
		}
		break
	}
	if k.Value().Kind() != yaml.ValueKindString {
		return "", fmt.Errorf("YAML mapping keys must be scalar strings")
	}
	raw, _ := k.Value().AsStr()
	key := norm.NFC.String(raw)
	if key == "" {
		return "", fmt.Errorf("YAML mapping keys must not be empty")
	}
	return key, nil
}

func satAddProvenance(a, b int) int {
	const ceiling = math.MaxInt / 2
	if a >= ceiling-b {
		return ceiling
	}
	return a + b
}

func satMulProvenance(a, factor int) int {
	const ceiling = math.MaxInt / 2
	if a <= 0 || factor <= 0 {
		return 1
	}
	if a >= ceiling/factor {
		return ceiling
	}
	return a * factor
}

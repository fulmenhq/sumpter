package extract

import (
	"context"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/antchfx/xpath"
	"github.com/fulmenhq/sumpter/internal/docnode"
	"github.com/fulmenhq/sumpter/internal/provenance"
)

const xpathStringRegexConformanceXML = `<?xml version="1.0" encoding="UTF-8"?>
<Catalog>
  <Record id="REC-001" flag="active">
    <SKU>  WGT-2026-ALPHA  </SKU>
    <RawCode>ab-12-cd</RawCode>
    <Price>42.50</Price>
    <PaddedPrice>
      42.50
    </PaddedPrice>
    <NegAmount> -12.75 </NegAmount>
    <PlaceholderAmount>TBD</PlaceholderAmount>
    <Qty>3</Qty>
    <Tag>primary</Tag>
    <EmptyNode></EmptyNode>
    <BlankNode>   </BlankNode>
    <Items>
      <Item code="ITM-01">  First   Line  </Item>
      <Item code="ITM-02">Second-Line</Item>
    </Items>
  </Record>
</Catalog>
`

// TestXPathStringAndRegexConformanceThreeRoutes verifies the promised XPath
// string and regular-expression function contract across DOM, streaming, and
// worker/indexed evaluation routes, including nested item_mapping.
func TestXPathStringAndRegexConformanceThreeRoutes(t *testing.T) {
	tmp := t.TempDir()
	xmlPath := writeXPathSumMultiplyFixture(t, tmp, "string-regex.xml", xpathStringRegexConformanceXML)

	mappings := []FieldMapping{
		{OutputField: "id_str", XPath: "string(@id)", Type: "string"},
		{OutputField: "concat_id_tag", XPath: "concat(@id, ':', Tag)", Type: "string"},
		{OutputField: "starts_rec", XPath: "starts-with(@id, 'REC-')", Type: "boolean"},
		{OutputField: "ends_alpha", XPath: "ends-with(normalize-space(SKU), '-ALPHA')", Type: "boolean"},
		{OutputField: "contains_year", XPath: "contains(SKU, '2026')", Type: "boolean"},
		{OutputField: "before_dash", XPath: "substring-before(normalize-space(SKU), '-')", Type: "string"},
		{OutputField: "after_dash", XPath: "substring-after(normalize-space(SKU), '-')", Type: "string"},
		{OutputField: "sub_2arg", XPath: "substring(normalize-space(SKU), 5)", Type: "string"},
		{OutputField: "sub_3arg", XPath: "substring(normalize-space(SKU), 5, 4)", Type: "string"},
		{OutputField: "sub_clipped", XPath: "substring('abc', 2, 100)", Type: "string"},
		{OutputField: "sub_unicode", XPath: "substring('café', 4, 1)", Type: "string"},
		{OutputField: "len_norm_sku", XPath: "string-length(normalize-space(SKU))", Type: "integer"},
		{OutputField: "len_unicode", XPath: "string-length('café')", Type: "integer"},
		{OutputField: "norm_sku", XPath: "normalize-space(SKU)", Type: "string"},
		{OutputField: "norm_nbsp", XPath: "normalize-space(' a\u00A0b ')", Type: "string"},
		{OutputField: "translate_code", XPath: "translate(RawCode, 'abcd-', 'ABCD_')", Type: "string"},
		{OutputField: "translate_unicode", XPath: "translate('café', 'é', 'e')", Type: "string"},
		{OutputField: "lower_sku", XPath: "lower-case(normalize-space(SKU))", Type: "string"},
		{OutputField: "num_price", XPath: "number(Price)", Type: "number"},
		{OutputField: "bool_present", XPath: "boolean(Tag)", Type: "boolean"},
		{OutputField: "bool_absent", XPath: "boolean(MissingNode)", Type: "boolean"},
		{OutputField: "bool_empty_elem", XPath: "boolean(EmptyNode)", Type: "boolean"},
		{OutputField: "bool_empty_str", XPath: "boolean(string(EmptyNode))", Type: "boolean"},
		{OutputField: "matches_sku", XPath: "matches(normalize-space(SKU), '^WGT-[0-9]{4}-[A-Z]+$')", Type: "boolean"},
		{OutputField: "matches_nomatch", XPath: "matches(normalize-space(SKU), '^NOPE-[0-9]+$')", Type: "boolean"},
		{OutputField: "matches_icase", XPath: "matches(normalize-space(SKU), '(?i)^wgt-[0-9]{4}-alpha$')", Type: "boolean"},
		{OutputField: "matches_absent_raw", XPath: "matches(MissingNode, '^$')", Type: "boolean"},
		{OutputField: "matches_absent_str", XPath: "matches(string(MissingNode), '^$')", Type: "boolean"},
		{OutputField: "matches_empty_elem", XPath: "matches(EmptyNode, '^$')", Type: "boolean"},
		{OutputField: "replace_punct", XPath: "replace(RawCode, '-', '_')", Type: "string"},
		{OutputField: "replace_nomatch", XPath: "replace(RawCode, '^NOMATCH$', 'X')", Type: "string"},
		{OutputField: "replace_zerowidth", XPath: "replace(RawCode, '^', 'PRE:')", Type: "string"},
		{OutputField: "replace_group", XPath: "replace(normalize-space(SKU), '^WGT-([0-9]{4})-([A-Z]+)$', '$2/$1')", Type: "string"},
		{OutputField: "replace_braced", XPath: "replace(normalize-space(SKU), '^WGT-(?P<yr>[0-9]{4})-(?P<tag>[A-Z]+)$', '${tag}:${yr}')", Type: "string"},
		{OutputField: "replace_dollar", XPath: "replace(Price, '^([0-9]+\\.[0-9]{2})$', '$$USD-$1')", Type: "string"},
		{OutputField: "replace_0_suffix", XPath: "replace('abc', 'abc', '${0}USD')", Type: "string"},
		{OutputField: "replace_0_unicode_suffix", XPath: "replace('abc', 'abc', '${0}é')", Type: "string"},
		{OutputField: "replace_0_punct_suffix", XPath: "replace('abc', 'abc', '$0€')", Type: "string"},
		{OutputField: "replace_1_suffix", XPath: "replace('abc', '(abc)', '$1USD')", Type: "string"},
		{OutputField: "replace_group_10", XPath: "replace('abcdefghij', '(a)(b)(c)(d)(e)(f)(g)(h)(i)(j)', '${10}')", Type: "string"},
		// NaN-safe numeric coercion guard across padded, negative, placeholder, empty, blank, and absent nodes
		{OutputField: "nan_guard_padded", XPath: "number(replace(normalize-space(PaddedPrice[matches(normalize-space(.), '^-?[0-9]+(\\.[0-9]+)?$')]), '^$', '0'))", Type: "number"},
		{OutputField: "nan_guard_negative", XPath: "number(replace(normalize-space(NegAmount[matches(normalize-space(.), '^-?[0-9]+(\\.[0-9]+)?$')]), '^$', '0'))", Type: "number"},
		{OutputField: "nan_guard_placeholder", XPath: "number(replace(normalize-space(PlaceholderAmount[matches(normalize-space(.), '^-?[0-9]+(\\.[0-9]+)?$')]), '^$', '0'))", Type: "number"},
		{OutputField: "nan_guard_empty", XPath: "number(replace(normalize-space(EmptyNode[matches(normalize-space(.), '^-?[0-9]+(\\.[0-9]+)?$')]), '^$', '0'))", Type: "number"},
		{OutputField: "nan_guard_blank", XPath: "number(replace(normalize-space(BlankNode[matches(normalize-space(.), '^-?[0-9]+(\\.[0-9]+)?$')]), '^$', '0'))", Type: "number"},
		{OutputField: "nan_guard_absent", XPath: "number(replace(normalize-space(MissingNode[matches(normalize-space(.), '^-?[0-9]+(\\.[0-9]+)?$')]), '^$', '0'))", Type: "number"},
		{
			OutputField: "items",
			XPath:       "Items/Item",
			Type:        "array",
			ItemMapping: []FieldMapping{
				{OutputField: "code_num", XPath: "replace(@code, '^ITM-', '')", Type: "string"},
				{OutputField: "norm_self", XPath: "normalize-space()", Type: "string"},
				{OutputField: "lower_norm", XPath: "lower-case(normalize-space(.))", Type: "string"},
				{OutputField: "is_itm", XPath: "matches(@code, '^ITM-[0-9]{2}$')", Type: "boolean"},
			},
		},
	}

	sig := &FileSignature{
		SignatureID:         "xpath-string-regex-sig",
		ConfidenceThreshold: 0.5,
		MatchPatterns:       []MatchPattern{{PatternID: "root", Selector: "/Catalog", Weight: 1.0}},
	}

	want := map[string]interface{}{
		"id_str":                   "REC-001",
		"concat_id_tag":            "REC-001:primary",
		"starts_rec":               true,
		"ends_alpha":               true,
		"contains_year":            true,
		"before_dash":              "WGT",
		"after_dash":               "2026-ALPHA",
		"sub_2arg":                 "2026-ALPHA",
		"sub_3arg":                 "2026",
		"sub_clipped":              "bc",
		"sub_unicode":              "é",
		"len_norm_sku":             int64(14),
		"len_unicode":              int64(4),
		"norm_sku":                 "WGT-2026-ALPHA",
		"norm_nbsp":                "a\u00A0b",
		"translate_code":           "AB_12_CD",
		"translate_unicode":        "cafe",
		"lower_sku":                "wgt-2026-alpha",
		"num_price":                float64(42.5),
		"bool_present":             true,
		"bool_absent":              false,
		"bool_empty_elem":          true,
		"bool_empty_str":           false,
		"matches_sku":              true,
		"matches_nomatch":          false,
		"matches_icase":            true,
		"matches_absent_raw":       false,
		"matches_absent_str":       true,
		"matches_empty_elem":       true,
		"replace_punct":            "ab_12_cd",
		"replace_nomatch":          "ab-12-cd",
		"replace_zerowidth":        "PRE:ab-12-cd",
		"replace_group":            "ALPHA/2026",
		"replace_braced":           "ALPHA:2026",
		"replace_dollar":           "$USD-42.50",
		"replace_0_suffix":         "abcUSD",
		"replace_0_unicode_suffix": "abcé",
		"replace_0_punct_suffix":   "abc€",
		"replace_1_suffix":         "abcUSD",
		"replace_group_10":         "j",
		"nan_guard_padded":         float64(42.5),
		"nan_guard_negative":       float64(-12.75),
		"nan_guard_placeholder":    float64(0),
		"nan_guard_empty":          float64(0),
		"nan_guard_blank":          float64(0),
		"nan_guard_absent":         float64(0),
		"items": []map[string]interface{}{
			{
				"code_num":   "01",
				"norm_self":  "First Line",
				"lower_norm": "first line",
				"is_itm":     true,
			},
			{
				"code_num":   "02",
				"norm_self":  "Second-Line",
				"lower_norm": "second-line",
				"is_itm":     true,
			},
		},
	}

	// 1. DOM route
	domCfg := preparedFieldConfig(t, mappings, "//Record", nil)
	domRes := ProcessFile(xmlPath, sig, domCfg, nil, false)
	if domRes.Error != nil {
		t.Fatalf("DOM ProcessFile: %v", domRes.Error)
	}
	assertUnionRouteRecords(t, "DOM", domRes.Records, want)

	// 2. Streaming route
	streamCfg := preparedFieldConfig(t, mappings, "//Record", nil)
	streamRes := ProcessFileStreaming(xmlPath, sig, streamCfg, nil)
	if streamRes.Error != nil {
		t.Fatalf("Streaming ProcessFileStreaming: %v", streamRes.Error)
	}
	assertUnionRouteRecords(t, "Streaming", streamRes.Records, want)

	sinkCfg := preparedFieldConfig(t, mappings, "//Record", nil)
	sink := &recordCollectingSink{}
	sinkRes := ProcessFileStreamingToSink(context.Background(), xmlPath, sig, sinkCfg, nil, provenance.RuntimeOptions{}, sink)
	if sinkRes.Error != nil {
		t.Fatalf("StreamingToSink: %v", sinkRes.Error)
	}
	assertUnionRouteRecords(t, "StreamingToSink", sink.Records(), want)

	// 3. Worker / indexed field evaluation route
	doc, err := parseXMLDoc(strings.NewReader(xpathStringRegexConformanceXML))
	if err != nil {
		t.Fatalf("parseXMLDoc: %v", err)
	}
	workerCfg := preparedFieldConfig(t, mappings, ".", nil)
	n := findNode(doc, "//Record[1]")
	if n == nil {
		t.Fatal("findNode //Record[1] returned nil")
	}
	fields, err := ExtractFieldsWithExternal(subDoc(doc, n), workerCfg, nil)
	if err != nil {
		t.Fatalf("worker ExtractFieldsWithExternal: %v", err)
	}
	if !reflect.DeepEqual(fields, want) {
		t.Fatalf("worker fields mismatch:\ngot:  %#v\nwant: %#v", fields, want)
	}
}

// TestXPathStringAndRegexLoadTimeAdmission verifies that invalid regexes,
// non-literal pattern/replacement arguments, XPath 2.0 flag arities, and
// invalid replacement group templates are rejected at config preparation time.
func TestXPathStringAndRegexLoadTimeAdmission(t *testing.T) {
	cases := []struct {
		name        string
		xpath       string
		wantSubstr  string
		inItemArray bool
	}{
		{
			name:       "matches invalid regex",
			xpath:      "matches(SKU, '[unclosed')",
			wantSubstr: `xpath matches() invalid regular expression "[unclosed"`,
		},
		{
			name:       "matches 3 args XPath 2.0 flags rejected",
			xpath:      "matches(SKU, '^WGT-', 'i')",
			wantSubstr: "xpath matches() requires 2 arguments (input, pattern), got 3",
		},
		{
			name:       "matches 1 arg rejected",
			xpath:      "matches(SKU)",
			wantSubstr: "xpath matches() requires 2 arguments (input, pattern), got 1",
		},
		{
			name:       "matches non-literal pattern path rejected",
			xpath:      "matches(SKU, PatternNode)",
			wantSubstr: "xpath matches() pattern (argument 2) must be a string literal",
		},
		{
			name:       "matches non-literal pattern concat rejected",
			xpath:      "matches(SKU, concat('^', Prefix))",
			wantSubstr: "xpath matches() pattern (argument 2) must be a string literal",
		},
		{
			name:       "matches numeric literal pattern rejected without panic",
			xpath:      "matches(SKU, 123)",
			wantSubstr: "xpath matches() pattern (argument 2) must be a string literal",
		},
		{
			name:       "replace invalid regex",
			xpath:      "replace(SKU, '(unclosed', 'x')",
			wantSubstr: `xpath replace() invalid regular expression "(unclosed"`,
		},
		{
			name:       "replace 4 args XPath 2.0 flags rejected",
			xpath:      "replace(SKU, '-', '_', 'i')",
			wantSubstr: "xpath replace() requires 3 arguments (input, pattern, replacement), got 4",
		},
		{
			name:       "replace non-literal pattern rejected",
			xpath:      "replace(SKU, PatternNode, '_')",
			wantSubstr: "xpath replace() pattern (argument 2) must be a string literal",
		},
		{
			name:       "replace non-literal replacement rejected",
			xpath:      "replace(SKU, '-', ReplNode)",
			wantSubstr: "xpath replace() replacement (argument 3) must be a string literal",
		},
		{
			name:       "replace out-of-range group $1 on 0-group pattern",
			xpath:      "replace(SKU, '^WGT-[0-9]+$', '$1')",
			wantSubstr: "references capturing group $1, but pattern \"^WGT-[0-9]+$\" has 0 capturing group(s)",
		},
		{
			name:       "replace out-of-range group $2 on 1-group pattern",
			xpath:      "replace(SKU, '^WGT-([0-9]+)$', '$2')",
			wantSubstr: "references capturing group $2, but pattern \"^WGT-([0-9]+)$\" has 1 capturing group(s)",
		},
		{
			name:       "replace unbraced multi-digit group $10 on 1-group pattern",
			xpath:      "replace(SKU, '^WGT-([0-9]+)$', '$10')",
			wantSubstr: `uses unbraced multi-digit group reference $10 (use braced "${10}"`,
		},
		{
			name:       "replace unbraced multi-digit group $10 on 10-group pattern rejected in favor of ${10}",
			xpath:      "replace('abcdefghij', '(a)(b)(c)(d)(e)(f)(g)(h)(i)(j)', '$10')",
			wantSubstr: `uses unbraced multi-digit group reference $10 (use braced "${10}"`,
		},
		{
			name:       "replace unbraced $0 followed by identifier suffix $0USD rejected",
			xpath:      "replace('abc', 'abc', '$0USD')",
			wantSubstr: `has unbraced "$0" followed by "U"`,
		},
		{
			name:       "replace unbraced $0 followed by Unicode letter suffix $0é rejected",
			xpath:      "replace('abc', 'abc', '$0é')",
			wantSubstr: `has unbraced "$0" followed by "é"`,
		},
		{
			name:       "replace unbraced $0 followed by Unicode digit suffix $0١ rejected",
			xpath:      "replace('abc', 'abc', '$0١')",
			wantSubstr: `has unbraced "$0" followed by "١"`,
		},
		{
			name:       "replace unbraced Unicode letter group reference $é rejected",
			xpath:      "replace('abc', '(abc)', '$é')",
			wantSubstr: `unbraced group reference starting at "$é"`,
		},
		{
			name:       "replace leading-zero braced group ${01} rejected",
			xpath:      "replace('abc', '(abc)', '${01}')",
			wantSubstr: "uses leading zero in numeric group reference ${01}",
		},
		{
			name:       "replace leading-zero unbraced group $01 rejected",
			xpath:      "replace('abc', '(abc)', '$01')",
			wantSubstr: "uses leading zero in numeric group reference $01",
		},
		{
			name:       "replace leading-zero braced group ${00} rejected",
			xpath:      "replace('abc', '(abc)', '${00}')",
			wantSubstr: "uses leading zero in numeric group reference ${00}",
		},
		{
			name:       "replace out-of-range braced group ${2}",
			xpath:      "replace(SKU, '^WGT-([0-9]+)$', '${2}')",
			wantSubstr: "references capturing group ${2}, but pattern \"^WGT-([0-9]+)$\" has 1 capturing group(s)",
		},
		{
			name:       "replace unknown named group ${other}",
			xpath:      "replace(SKU, '^WGT-(?P<id>[0-9]+)$', '${other}')",
			wantSubstr: "references unknown named capturing group ${other}",
		},
		{
			name:       "replace unbraced named group $id",
			xpath:      "replace(SKU, '^WGT-(?P<id>[0-9]+)$', '$id')",
			wantSubstr: "unbraced group reference starting at \"$id\"",
		},
		{
			name:       "replace XPath 2.0 backslash-dollar escape rejected",
			xpath:      `replace(SKU, '^WGT-', '\$1')`,
			wantSubstr: `uses XPath 2.0 '\$' escape`,
		},
		{
			name:       "replace $$1 with capturing group rejected",
			xpath:      "replace(SKU, '^WGT-([0-9]+)$', '$$1')",
			wantSubstr: "cannot combine '$$' with a leading digit when pattern",
		},
		{
			name:       "replace trailing bare dollar rejected",
			xpath:      "replace(SKU, '-', 'USD$')",
			wantSubstr: "trailing unescaped '$'",
		},
		{
			name:       "replace unclosed braced group rejected",
			xpath:      "replace(SKU, '^WGT-([0-9]+)$', '${1')",
			wantSubstr: "unclosed '${'",
		},
		{
			name:       "nested replace inside first argument validated",
			xpath:      "replace(replace(SKU, '[bad', 'x'), '-', '_')",
			wantSubstr: `xpath replace() invalid regular expression "[bad"`,
		},
		{
			name:        "nested item_mapping invalid regex rejected at prepare",
			xpath:       "matches(@code, '[unclosed')",
			wantSubstr:  `xpath matches() invalid regular expression "[unclosed"`,
			inItemArray: true,
		},
		{
			name:       "lower-case 0 args rejected without compile panic",
			xpath:      "lower-case()",
			wantSubstr: "xpath lower-case() requires 1 argument (input), got 0",
		},
		{
			name:       "starts-with 1 arg rejected without compile panic",
			xpath:      "starts-with(SKU)",
			wantSubstr: "xpath starts-with() requires 2 arguments, got 1",
		},
		{
			name:       "replace $$0 on zero-capture pattern rejected",
			xpath:      "replace(SKU, '^free$', '$$0.00')",
			wantSubstr: "cannot combine '$$' with '0'",
		},
		{
			name:       "replace $$0 on capturing pattern rejected",
			xpath:      "replace(SKU, '^([0-9]+)$', '$$0.$1')",
			wantSubstr: "cannot combine '$$' with '0'",
		},
		{
			name:       "ends-with 1 arg rejected without compile panic",
			xpath:      "ends-with(SKU)",
			wantSubstr: "xpath ends-with() requires 2 arguments, got 1",
		},
		{
			name:       "contains 1 arg rejected without compile panic",
			xpath:      "contains(SKU)",
			wantSubstr: "xpath contains() requires 2 arguments, got 1",
		},
		{
			name:       "string-length 2 args rejected",
			xpath:      "string-length('abc', 'ignored')",
			wantSubstr: "xpath string-length() accepts at most 1 argument, got 2",
		},
		{
			name:       "normalize-space 2 args rejected",
			xpath:      "normalize-space(' abc ', 'ignored')",
			wantSubstr: "xpath normalize-space() accepts at most 1 argument, got 2",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mappings []FieldMapping
			if tc.inItemArray {
				mappings = []FieldMapping{
					{
						OutputField: "items",
						XPath:       "Items/Item",
						Type:        "array",
						ItemMapping: []FieldMapping{
							{OutputField: "bad_item_field", XPath: tc.xpath, Type: "boolean"},
						},
					},
				}
			} else {
				mappings = []FieldMapping{
					{OutputField: "bad_field", XPath: tc.xpath, Type: "string"},
				}
			}
			cfg := &ExtractRecordMatch{
				RecordType:     "test_record",
				MatchSelectors: []MatchSelector{{XPath: "//Record"}},
				FieldMappings:  mappings,
			}
			err := PrepareRecordMatch(cfg)
			if err == nil {
				t.Fatalf("expected PrepareRecordMatch error containing %q, got nil", tc.wantSubstr)
			}
			if !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("PrepareRecordMatch error = %q, want substring %q", err.Error(), tc.wantSubstr)
			}
		})
	}
}

type panickingValueNavigator struct {
	xpath.NodeNavigator
	panicElement string
	panicked     *atomic.Bool
}

func (p *panickingValueNavigator) Copy() xpath.NodeNavigator {
	return &panickingValueNavigator{
		NodeNavigator: p.NodeNavigator.Copy(),
		panicElement:  p.panicElement,
		panicked:      p.panicked,
	}
}

func (p *panickingValueNavigator) MoveTo(other xpath.NodeNavigator) bool {
	if wrapped, ok := other.(*panickingValueNavigator); ok {
		other = wrapped.NodeNavigator
	}
	return p.NodeNavigator.MoveTo(other)
}

func (p *panickingValueNavigator) Value() string {
	if p.LocalName() == p.panicElement {
		if p.panicked != nil {
			p.panicked.Store(true)
		}
		panic("synthetic XPath navigator panic")
	}
	return p.NodeNavigator.Value()
}

type panickingValueNode struct {
	docnode.Node
	panicElement string
	panicked     *atomic.Bool
}

func (p panickingValueNode) Navigator() xpath.NodeNavigator {
	return &panickingValueNavigator{
		NodeNavigator: p.Node.Navigator(),
		panicElement:  p.panicElement,
		panicked:      p.panicked,
	}
}

type panickingValueFormat struct {
	docnode.Format
	panicElement string
	panicked     *atomic.Bool
}

func (f panickingValueFormat) NodeOf(nav xpath.NodeNavigator) (docnode.Node, bool) {
	if wrapped, ok := nav.(*panickingValueNavigator); ok {
		nav = wrapped.NodeNavigator
	}
	n, ok := f.Format.NodeOf(nav)
	if !ok {
		return nil, false
	}
	return panickingValueNode{Node: n, panicElement: f.panicElement, panicked: f.panicked}, true
}

type panickingValueDocument struct {
	root   docnode.Node
	format docnode.Format
}

func (d panickingValueDocument) Root() docnode.Node     { return d.root }
func (d panickingValueDocument) Format() docnode.Format { return d.format }

// TestXPathRuntimePanicContainment verifies that runtime panics during XPath
// evaluation are caught by recover() in evaluateXPathValue, evaluateNodeSet,
// evaluateXPathBoolean, and evaluateCompiledXPathBoolean and returned as
// field-attributed errors (or false for signature pattern matching) rather than
// crashing the process.
func TestXPathRuntimePanicContainment(t *testing.T) {
	doc, err := parseXMLDoc(strings.NewReader(xpathStringRegexConformanceXML))
	if err != nil {
		t.Fatalf("parseXMLDoc: %v", err)
	}
	rec := findNode(doc, "//Record[1]")
	if rec == nil {
		t.Fatal("findNode //Record[1] returned nil")
	}

	t.Run("top-level-field-panic-attributed", func(t *testing.T) {
		var panicked atomic.Bool
		panicDoc := panickingValueDocument{
			root:   panickingValueNode{Node: rec, panicElement: "Tag", panicked: &panicked},
			format: panickingValueFormat{Format: doc.Format(), panicElement: "Tag", panicked: &panicked},
		}
		cfg := preparedFieldConfig(t, []FieldMapping{
			{OutputField: "overflow_sub", XPath: "string(Tag)", Type: "string"},
		}, ".", nil)

		_, err := ExtractFieldsWithExternal(panicDoc, cfg, nil)
		if !panicked.Load() {
			t.Fatal("expected synthetic panic to fire during top-level evaluation")
		}
		if err == nil {
			t.Fatal("expected error from panicking top-level XPath evaluation, got nil")
		}
		if !strings.Contains(err.Error(), "overflow_sub") || !strings.Contains(err.Error(), "panicked") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("nested-item-mapping-panic-attributed", func(t *testing.T) {
		var panicked atomic.Bool
		itemPanicDoc := panickingValueDocument{
			root:   panickingValueNode{Node: rec, panicElement: "Item", panicked: &panicked},
			format: panickingValueFormat{Format: doc.Format(), panicElement: "Item", panicked: &panicked},
		}
		cfg := preparedFieldConfig(t, []FieldMapping{
			{
				OutputField: "items",
				XPath:       "Items/Item",
				Type:        "array",
				ItemMapping: []FieldMapping{
					{OutputField: "bad_item_sub", XPath: "normalize-space(.)", Type: "string"},
				},
			},
		}, ".", nil)

		_, err := ExtractFieldsWithExternal(itemPanicDoc, cfg, nil)
		if !panicked.Load() {
			t.Fatal("expected synthetic panic to fire during nested item_mapping evaluation")
		}
		if err == nil {
			t.Fatal("expected error from panicking nested item_mapping XPath evaluation, got nil")
		}
		if !strings.Contains(err.Error(), "bad_item_sub") || !strings.Contains(err.Error(), "panicked") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("node-set-predicate-panic-recovered", func(t *testing.T) {
		var panicked atomic.Bool
		itemPanicNode := panickingValueNode{Node: rec, panicElement: "Item", panicked: &panicked}
		itemPanicFmt := panickingValueFormat{Format: doc.Format(), panicElement: "Item", panicked: &panicked}
		xp, err := compileXPath("Items/Item[normalize-space(.) = 'x']", nil)
		if err != nil {
			t.Fatalf("compileXPath: %v", err)
		}
		_, err = evaluateNodeSet(itemPanicFmt, itemPanicNode, xp, "Items/Item[normalize-space(.) = 'x']")
		if !panicked.Load() {
			t.Fatal("expected synthetic panic to fire during evaluateNodeSet")
		}
		if err == nil || !strings.Contains(err.Error(), "panicked") {
			t.Fatalf("expected panic error from evaluateNodeSet, got: %v", err)
		}
	})

	t.Run("xpath-boolean-panic-recovered", func(t *testing.T) {
		var panicked atomic.Bool
		rootPanicNode := panickingValueNode{Node: doc.Root(), panicElement: "Tag", panicked: &panicked}
		matched, err := evaluateXPathBoolean(rootPanicNode, "string(//Tag)")
		if !panicked.Load() {
			t.Fatal("expected synthetic panic to fire during evaluateXPathBoolean")
		}
		if matched || err == nil || !strings.Contains(err.Error(), "panicked") {
			t.Fatalf("expected false + panic error from evaluateXPathBoolean, got matched=%v err=%v", matched, err)
		}
	})

	t.Run("signature-match-pattern-panic-recovered", func(t *testing.T) {
		pat := MatchPattern{
			PatternID: "panic-sig",
			Selector:  "string(//Tag)",
			Weight:    1.0,
		}
		if !matchesPattern(doc.Root(), pat, nil) {
			t.Fatal("expected non-panicking baseline matchesPattern(doc.Root()) to return true")
		}
		var panicked atomic.Bool
		rootPanicNode := panickingValueNode{Node: doc.Root(), panicElement: "Tag", panicked: &panicked}
		got := matchesPattern(rootPanicNode, pat, nil)
		if !panicked.Load() {
			t.Fatal("expected synthetic panic to fire inside matchesPattern / evaluateCompiledXPathBoolean")
		}
		if got {
			t.Fatal("expected matchesPattern to recover panic and return false, got true")
		}
	})
}

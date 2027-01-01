package provenance

import (
	"regexp"
	"strings"
	"testing"
)

func TestCanonicalizeYAML_MapOrderEquivalent(t *testing.T) {
	left, err := CanonicalizeYAML([]byte("b: 2\na: 1\n"))
	if err != nil {
		t.Fatalf("CanonicalizeYAML left: %v", err)
	}
	right, err := CanonicalizeYAML([]byte("a: 1\nb: 2\n"))
	if err != nil {
		t.Fatalf("CanonicalizeYAML right: %v", err)
	}

	if string(left) != `{"a":1,"b":2}` {
		t.Fatalf("canonical JSON = %s", left)
	}
	if string(left) != string(right) {
		t.Fatalf("map order changed canonical bytes:\nleft:  %s\nright: %s", left, right)
	}
}

func TestRecipeContentHash_FormatAndStability(t *testing.T) {
	signatureA := []byte("signature_id: sig\nname: Test\n")
	signatureB := []byte("name: Test\nsignature_id: sig\n")
	extractA := []byte("record_type: sale\nfield_mappings:\n  - output_field: total\n    xpath: Total\n    type: number\n")
	extractB := []byte("field_mappings:\n  - type: number\n    xpath: Total\n    output_field: total\nrecord_type: sale\n")

	hashA, err := RecipeContentHash(signatureA, extractA)
	if err != nil {
		t.Fatalf("RecipeContentHash A: %v", err)
	}
	hashB, err := RecipeContentHash(signatureB, extractB)
	if err != nil {
		t.Fatalf("RecipeContentHash B: %v", err)
	}

	if hashA != hashB {
		t.Fatalf("equivalent YAML produced different hashes:\nA: %s\nB: %s", hashA, hashB)
	}

	if !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(hashA) {
		t.Fatalf("hash format = %q", hashA)
	}
}

func TestRecipeContentHash_ApplicabilityChangesHash(t *testing.T) {
	signature := []byte("signature_id: sig\nname: Test\n")
	extract := []byte("record_type: sample\nfield_mappings: []\n")
	applicabilityA := []byte("applicability:\n  type: xpath\n  expression: count(//A) > 0\n")
	applicabilityB := []byte("applicability:\n  expression: count(//B) > 0\n  type: xpath\n")

	baseHash, err := RecipeContentHash(signature, extract)
	if err != nil {
		t.Fatalf("RecipeContentHash base: %v", err)
	}
	nilOptionalHash, err := RecipeContentHash(signature, extract, nil)
	if err != nil {
		t.Fatalf("RecipeContentHash nil optional: %v", err)
	}
	if baseHash != nilOptionalHash {
		t.Fatalf("nil optional applicability changed hash: base=%s nil=%s", baseHash, nilOptionalHash)
	}

	appHashA, err := RecipeContentHash(signature, extract, applicabilityA)
	if err != nil {
		t.Fatalf("RecipeContentHash applicability A: %v", err)
	}
	appHashB, err := RecipeContentHash(signature, extract, applicabilityB)
	if err != nil {
		t.Fatalf("RecipeContentHash applicability B: %v", err)
	}
	if appHashA == baseHash {
		t.Fatalf("applicability hash matched base hash: %s", appHashA)
	}
	if appHashA == appHashB {
		t.Fatalf("different applicability predicates produced same hash: %s", appHashA)
	}
}

func TestCanonicalizeYAML_NumberBehavior(t *testing.T) {
	intJSON, err := CanonicalizeYAML([]byte("value: 1\n"))
	if err != nil {
		t.Fatalf("CanonicalizeYAML int: %v", err)
	}
	floatJSON, err := CanonicalizeYAML([]byte("value: 1.0\n"))
	if err != nil {
		t.Fatalf("CanonicalizeYAML float: %v", err)
	}
	if string(intJSON) != string(floatJSON) {
		t.Fatalf("1 and 1.0 should canonicalize identically:\nint:   %s\nfloat: %s", intJSON, floatJSON)
	}

	if _, err := CanonicalizeYAML([]byte("value: 9007199254740992\n")); err == nil {
		t.Fatal("expected unsafe big integer to fail")
	}
	if _, err := CanonicalizeYAML([]byte("value: .nan\n")); err == nil {
		t.Fatal("expected NaN to fail")
	}
	if _, err := CanonicalizeYAML([]byte("value: .inf\n")); err == nil {
		t.Fatal("expected Inf to fail")
	}
}

func TestCanonicalizeYAML_NilVsEmpty(t *testing.T) {
	nilJSON, err := CanonicalizeYAML([]byte("value:\n"))
	if err != nil {
		t.Fatalf("CanonicalizeYAML nil: %v", err)
	}
	emptyMapJSON, err := CanonicalizeYAML([]byte("value: {}\n"))
	if err != nil {
		t.Fatalf("CanonicalizeYAML empty map: %v", err)
	}
	emptySliceJSON, err := CanonicalizeYAML([]byte("value: []\n"))
	if err != nil {
		t.Fatalf("CanonicalizeYAML empty slice: %v", err)
	}

	if string(nilJSON) == string(emptyMapJSON) || string(nilJSON) == string(emptySliceJSON) || string(emptyMapJSON) == string(emptySliceJSON) {
		t.Fatalf("nil, empty map, and empty slice must remain distinct: %s / %s / %s", nilJSON, emptyMapJSON, emptySliceJSON)
	}
}

func TestCanonicalizeYAML_NormalizesUnicodeToNFC(t *testing.T) {
	composed, err := CanonicalizeYAML([]byte("name: \"é\"\n"))
	if err != nil {
		t.Fatalf("CanonicalizeYAML composed: %v", err)
	}
	decomposed, err := CanonicalizeYAML([]byte("name: \"e\u0301\"\n"))
	if err != nil {
		t.Fatalf("CanonicalizeYAML decomposed: %v", err)
	}

	if string(composed) != string(decomposed) {
		t.Fatalf("NFC-equivalent strings must canonicalize identically:\ncomposed:   %s\ndecomposed: %s", composed, decomposed)
	}
	if !strings.Contains(string(composed), "é") {
		t.Fatalf("canonical JSON should contain NFC string, got %s", composed)
	}
}

func TestCanonicalizeYAML_RejectsDuplicateAfterNFC(t *testing.T) {
	_, err := CanonicalizeYAML([]byte("\"é\": 1\n\"e\u0301\": 2\n"))
	if err == nil {
		t.Fatal("expected duplicate NFC-normalized keys to fail")
	}
}

func TestCanonicalizeYAML_AcceptsDeepAndLargeAssets(t *testing.T) {
	deep := strings.Repeat("[", 200) + strings.Repeat("]", 200) + "\n"
	if _, err := CanonicalizeYAML([]byte(deep)); err != nil {
		t.Fatalf("CanonicalizeYAML deep: %v", err)
	}

	// Each '<' expands to six JSON bytes, so this exceeds 16 MiB once marshaled.
	large := "description: \"" + strings.Repeat("<", 3<<20) + "\"\n"
	if _, err := CanonicalizeYAML([]byte(large)); err != nil {
		t.Fatalf("CanonicalizeYAML large: %v", err)
	}
}

func TestCanonicalizeYAML_RejectsNoncharacters(t *testing.T) {
	for name, input := range map[string]string{
		"value BMP literal":    "a: \"x\uFDD0y\"\n",
		"value BMP escaped":    "a: \"x\\uFFFFy\"\n",
		"value astral escaped": "a: \"x\\U0001FFFEy\"\n",
		"value astral literal": "a: \"x\U0010FFFFy\"\n",
		"key BMP escaped":      "\"k\\uFFFE\": 1\n",
		"key astral escaped":   "\"k\\U0001FFFF\": 1\n",
	} {
		if _, err := CanonicalizeYAML([]byte(input)); err == nil || !strings.Contains(err.Error(), "noncharacter") {
			t.Fatalf("%s: err = %v, want noncharacter refusal", name, err)
		}
	}
}

func TestCanonicalizeYAML_AcceptsValidUnicode(t *testing.T) {
	got, err := CanonicalizeYAML([]byte("\"k\U0001F600\": \"x\uFDCF\uFDF0\uFFFD\U0001FFFD\u2028y\"\n"))
	if err != nil {
		t.Fatalf("CanonicalizeYAML valid Unicode: %v", err)
	}
	want := "{\"k\U0001F600\":\"x\uFDCF\uFDF0\uFFFD\U0001FFFD\u2028y\"}"
	if string(got) != want {
		t.Fatalf("canonical JSON = %q, want %q", got, want)
	}
}

// Golden bytes cross-checked against the previous JCS library: number
// formatting thresholds, string escapes and UTF-16 key order.
func TestCanonicalizeYAML_GoldenJCSBytes(t *testing.T) {
	input := []byte("\"\\uE000\": 1\n\"\\U00010000\": 2\nb: [1.0e-7, 0.000001, 1.0e+21, 1.0e+20, -0.0, 0.1, 100, -9007199254740991]\nc: \"tab\\tnul\\x01 slash/ lt< amp& ls\\u2028 q\\\" bs\\\\\"\n")
	want := "{\"b\":[1e-7,0.000001,1e+21,100000000000000000000,0,0.1,100,-9007199254740991],\"c\":\"tab\\tnul\\u0001 slash/ lt< amp& ls\u2028 q\\\" bs\\\\\",\"\U00010000\":2,\"\uE000\":1}"

	got, err := CanonicalizeYAML(input)
	if err != nil {
		t.Fatalf("CanonicalizeYAML: %v", err)
	}
	if string(got) != want {
		t.Fatalf("canonical JSON = %q, want %q", got, want)
	}

	hash, err := RecipeContentHash(input, []byte("a: 1\n"))
	if err != nil {
		t.Fatalf("RecipeContentHash: %v", err)
	}
	if hash != "sha256:1f380b479482fccb003ef49ed688246a4c8f2b83ed1ca7adc84f5272ff4b453f" {
		t.Fatalf("RecipeContentHash = %s", hash)
	}
}

func TestCanonicalizeYAML_RejectsAliasesMergeKeysEmptyAndMultiDoc(t *testing.T) {
	t.Run("single_alias_rejected", func(t *testing.T) {
		_, err := CanonicalizeYAML([]byte("base: &b\n  k: 1\ncopy: *b\n"))
		if err == nil || !strings.Contains(err.Error(), "YAML aliases are not supported") {
			t.Fatalf("expected alias rejection, got %v", err)
		}
	})

	t.Run("multi_alias_expansion_rejected_bounded", func(t *testing.T) {
		_, err := CanonicalizeYAML([]byte("a: &a [1, 2]\nb: [*a, *a, *a]\n"))
		if err == nil || !strings.Contains(err.Error(), "YAML aliases are not supported") {
			t.Fatalf("expected multi-alias rejection, got %v", err)
		}
	})

	t.Run("merge_key_rejected", func(t *testing.T) {
		_, err := CanonicalizeYAML([]byte("<<: {a: 1}\nb: 2\n"))
		if err == nil {
			t.Fatal("expected merge key << to be rejected")
		}
	})

	t.Run("empty_and_comment_only_rejected", func(t *testing.T) {
		for _, input := range []string{"", "   \n# comment only\n"} {
			_, err := CanonicalizeYAML([]byte(input))
			if err == nil || !strings.Contains(err.Error(), "YAML document is empty") {
				t.Fatalf("input %q: expected empty document rejection, got %v", input, err)
			}
		}
	})

	t.Run("explicit_document_start_null_accepted", func(t *testing.T) {
		got, err := CanonicalizeYAML([]byte("---\n"))
		if err != nil {
			t.Fatalf("explicit empty document failed: %v", err)
		}
		if string(got) != "null" {
			t.Fatalf("got %q, want \"null\"", got)
		}
	})

	t.Run("multi_document_stream_rejected", func(t *testing.T) {
		_, err := CanonicalizeYAML([]byte("a: 1\n---\nb: 2\n"))
		if err == nil {
			t.Fatal("expected multi-document YAML stream to be rejected")
		}
	})

	t.Run("unknown_tag_preserved_and_nfc_normalized", func(t *testing.T) {
		got, err := CanonicalizeYAML([]byte("v: !custom \"e\u0301\"\n"))
		if err != nil {
			t.Fatalf("unknown tag failed: %v", err)
		}
		if string(got) != "{\"v\":\"é\"}" {
			t.Fatalf("got %q, want %q", got, "{\"v\":\"é\"}")
		}
	})
}

func TestCanonicalizeYAML_YAML12CoreSchemaScalarAndKeySemantics(t *testing.T) {
	t.Run("underscored_float_resolves_as_string_distinct_from_plain_float", func(t *testing.T) {
		plainFloatA, err := CanonicalizeYAML([]byte("confidence_threshold: 0.8\n"))
		if err != nil {
			t.Fatalf("plain 0.8: %v", err)
		}
		plainFloatB, err := CanonicalizeYAML([]byte("confidence_threshold: 0.80\n"))
		if err != nil {
			t.Fatalf("plain 0.80: %v", err)
		}
		if string(plainFloatA) != `{"confidence_threshold":0.8}` || string(plainFloatA) != string(plainFloatB) {
			t.Fatalf("expected 0.8 and 0.80 to canonicalize to {\"confidence_threshold\":0.8}, got %s and %s", plainFloatA, plainFloatB)
		}

		unquotedUnderscore, err := CanonicalizeYAML([]byte("confidence_threshold: 0.8_0\n"))
		if err != nil {
			t.Fatalf("unquoted 0.8_0: %v", err)
		}
		quotedUnderscore, err := CanonicalizeYAML([]byte("confidence_threshold: \"0.8_0\"\n"))
		if err != nil {
			t.Fatalf("quoted 0.8_0: %v", err)
		}
		if string(unquotedUnderscore) != `{"confidence_threshold":"0.8_0"}` {
			t.Fatalf("got %s, want {\"confidence_threshold\":\"0.8_0\"}", unquotedUnderscore)
		}
		if string(unquotedUnderscore) != string(quotedUnderscore) {
			t.Fatalf("unquoted and quoted 0.8_0 differed: %s vs %s", unquotedUnderscore, quotedUnderscore)
		}

		hashNumeric, err := RecipeContentHash([]byte("confidence_threshold: 0.80\n"), []byte("a: 1\n"))
		if err != nil {
			t.Fatalf("RecipeContentHash numeric: %v", err)
		}
		hashUnderscored, err := RecipeContentHash([]byte("confidence_threshold: 0.8_0\n"), []byte("a: 1\n"))
		if err != nil {
			t.Fatalf("RecipeContentHash underscored: %v", err)
		}
		if hashNumeric == hashUnderscored {
			t.Fatalf("expected distinct RecipeContentHash for YAML 1.2 Core 0.80 vs 0.8_0, both produced %s", hashNumeric)
		}
	})

	t.Run("underscored_int_and_yaml11_booleans_resolve_as_strings_while_core_radices_resolve_as_ints", func(t *testing.T) {
		cases := []struct {
			name string
			yaml string
			want string
		}{
			{name: "plain_int", yaml: "n: 1000\n", want: `{"n":1000}`},
			{name: "unquoted_underscored_int", yaml: "n: 1_000\n", want: `{"n":"1_000"}`},
			{name: "quoted_underscored_int", yaml: "n: \"1_000\"\n", want: `{"n":"1_000"}`},
			{name: "core_hex_int", yaml: "n: 0x10\n", want: `{"n":16}`},
			{name: "core_octal_int", yaml: "n: 0o10\n", want: `{"n":8}`},
			{name: "leading_zero_decimal_in_yaml12", yaml: "n: 010\n", want: `{"n":10}`},
			{name: "yaml11_yes_is_string_in_yaml12", yaml: "flag: yes\n", want: `{"flag":"yes"}`},
			{name: "yaml11_off_is_string_in_yaml12", yaml: "flag: off\n", want: `{"flag":"off"}`},
		}
		for _, tc := range cases {
			got, err := CanonicalizeYAML([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("%s: CanonicalizeYAML(%q) failed: %v", tc.name, tc.yaml, err)
			}
			if string(got) != tc.want {
				t.Fatalf("%s: got %s, want %s", tc.name, got, tc.want)
			}
		}
	})

	t.Run("non_string_mapping_keys_rejected", func(t *testing.T) {
		for _, input := range []string{"123: \"v\"\n", "true: \"v\"\n"} {
			_, err := CanonicalizeYAML([]byte(input))
			if err == nil || !strings.Contains(err.Error(), "YAML mapping keys must be scalar strings") {
				t.Fatalf("input %q: expected non-string key rejection, got %v", input, err)
			}
		}
	})
}

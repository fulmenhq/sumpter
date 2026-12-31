package validation

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fulmenhq/goneat/pkg/schema"
)

type trapRoundTripper struct {
	calls atomic.Int64
}

func (rt *trapRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.calls.Add(1)
	return nil, errors.New("unexpected network request to " + req.URL.Redacted())
}

func assertNoUnimplementedFlagHints(t *testing.T, msg string) {
	t.Helper()
	for _, forbidden := range []string{"--allow-", "--schema-"} {
		if strings.Contains(msg, forbidden) {
			t.Fatalf("error message mentions unimplemented flag prefix %q: %s", forbidden, msg)
		}
	}
}

func TestWrapSchemaCompileErrorPassthroughAndConstantTime(t *testing.T) {
	if err := WrapSchemaCompileError(nil); err != nil {
		t.Fatalf("WrapSchemaCompileError(nil) = %v, want nil", err)
	}
	plainErr := errors.New("plain non-admission failure")
	if got := WrapSchemaCompileError(plainErr); !errors.Is(got, plainErr) || got.Error() != plainErr.Error() {
		t.Fatalf("WrapSchemaCompileError(plainErr) = %v, want unchanged %v", got, plainErr)
	}
	customReason := &schema.AdmissionError{Reason: "limit-exceeded", Detail: "pattern budget"}
	wrapped := WrapSchemaCompileError(customReason)
	if wrapped == nil || !strings.Contains(wrapped.Error(), "offline schema compilation refused schema (limit-exceeded)") {
		t.Fatalf("WrapSchemaCompileError(limit-exceeded) = %v, want default reason wrapper", wrapped)
	}
	var unwrapped *schema.AdmissionError
	if !errors.As(wrapped, &unwrapped) || unwrapped.Reason != "limit-exceeded" {
		t.Fatalf("expected wrapped *schema.AdmissionError with limit-exceeded, got %v", wrapped)
	}

	// Regression test for diagnostic work bound: a schema with 20,000 scalar
	// keys, 2,000 aliased local pointers, and 1 unresolved external $ref must
	// format its refusal without quadratic AST re-scanning.
	var b strings.Builder
	b.WriteString(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","$defs":{"heavy":{"type":"object","properties":{`)
	for i := 0; i < 20000; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		_, _ = fmt.Fprintf(&b, `"k%d":{"type":"string"}`, i)
	}
	b.WriteString(`}}},"properties":{"ext":{"$ref":"https://schemas.example.org/common/address.json"}`)
	for i := 0; i < 2000; i++ {
		_, _ = fmt.Fprintf(&b, `,"a%d":{"$ref":"#/$defs/%%68eavy"}`, i)
	}
	b.WriteString(`}}`)

	rawErr := &schema.AdmissionError{
		Reason: "unresolved-reference",
		Err:    errors.New(`failing loading "https://schemas.example.org/common/address.json": reference is not in the admitted resource set`),
	}
	start := time.Now()
	gotErr := WrapSchemaCompileError(rawErr)
	elapsed := time.Since(start)
	if gotErr == nil || !strings.Contains(gotErr.Error(), "offline schema compilation refused a $schema or $ref that is not built in") {
		t.Fatalf("unexpected wrapped error: %v", gotErr)
	}
	if elapsed > 50*time.Millisecond {
		t.Fatalf("WrapSchemaCompileError took %v, want O(1) (< 50ms)", elapsed)
	}

	// Full compile + wrap on the 295 KB schema also stays fast.
	fullStart := time.Now()
	if _, err := CompileSchemaValidator([]byte(b.String())); err == nil {
		t.Fatal("expected external $ref refusal on large aliased schema")
	}
	if fullElapsed := time.Since(fullStart); fullElapsed > 2*time.Second {
		t.Fatalf("CompileSchemaValidator on large aliased schema took %v, want < 2s", fullElapsed)
	}
}

func TestOfflineSupportedSchemaDialects(t *testing.T) {
	trap := &trapRoundTripper{}
	origDefaultTransport := http.DefaultTransport
	origClientTransport := http.DefaultClient.Transport
	http.DefaultTransport = trap
	http.DefaultClient.Transport = trap
	t.Cleanup(func() {
		http.DefaultTransport = origDefaultTransport
		http.DefaultClient.Transport = origClientTransport
	})

	dialects := []struct {
		name       string
		schemaLine string
		defsKey    string
	}{
		{name: "no_schema_defaults_to_draft07", schemaLine: "", defsKey: "definitions"},
		{name: "draft_04_http_hash", schemaLine: `"$schema": "http://json-schema.org/draft-04/schema#",`, defsKey: "definitions"},
		{name: "draft_04_https", schemaLine: `"$schema": "https://json-schema.org/draft-04/schema",`, defsKey: "definitions"},
		{name: "draft_06_http_hash", schemaLine: `"$schema": "http://json-schema.org/draft-06/schema#",`, defsKey: "definitions"},
		{name: "draft_07_http_hash", schemaLine: `"$schema": "http://json-schema.org/draft-07/schema#",`, defsKey: "definitions"},
		{name: "draft_2019_09_https", schemaLine: `"$schema": "https://json-schema.org/draft/2019-09/schema",`, defsKey: "$defs"},
		{name: "draft_2020_12_https", schemaLine: `"$schema": "https://json-schema.org/draft/2020-12/schema",`, defsKey: "$defs"},
	}

	for _, tc := range dialects {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{
  ` + tc.schemaLine + `
  "type": "object",
  "` + tc.defsKey + `": {
    "widgetId": { "type": "string", "minLength": 2 }
  },
  "properties": {
    "id": { "$ref": "#/` + tc.defsKey + `/widgetId" }
  },
  "required": ["id"]
}`
			v, err := CompileSchemaValidator([]byte(raw))
			if err != nil {
				t.Fatalf("CompileSchemaValidator failed: %v", err)
			}
			res, err := v.Validate(map[string]interface{}{"id": "W-100"})
			if err != nil {
				t.Fatalf("Validate failed: %v", err)
			}
			if !res.Valid {
				t.Fatalf("expected valid result, got errors: %+v", res.Errors)
			}
			badRes, err := v.Validate(map[string]interface{}{"id": "W"})
			if err != nil {
				t.Fatalf("Validate invalid instance failed: %v", err)
			}
			if badRes.Valid {
				t.Fatal("expected minLength failure for 1-char id")
			}
		})
	}

	t.Run("yaml_schema_compiles_offline", func(t *testing.T) {
		yamlSchema := `$schema: "https://json-schema.org/draft/2020-12/schema"
type: object
properties:
  id:
    type: string
required:
  - id
`
		v, err := CompileSchemaValidator([]byte(yamlSchema))
		if err != nil {
			t.Fatalf("CompileSchemaValidator YAML: %v", err)
		}
		res, err := v.Validate(map[string]interface{}{"id": "W-200"})
		if err != nil || !res.Valid {
			t.Fatalf("Validate YAML schema result = %+v, err = %v", res, err)
		}
	})

	if got := trap.calls.Load(); got != 0 {
		t.Fatalf("observed %d HTTP transport calls during offline compilation/validation, want 0", got)
	}
}

func TestOfflineSchemaRefusalDiagnostics(t *testing.T) {
	cases := []struct {
		name           string
		schema         string
		wantReason     string
		wantSubstrings []string
		notSubstrings  []string
	}{
		{
			name: "unknown_json_schema_org_draft",
			schema: `{
  "$schema": "https://json-schema.org/draft/2099-01/schema",
  "type": "object"
}`,
			wantReason: "unsupported-dialect",
			wantSubstrings: []string{
				"offline schema compilation refused unsupported JSON Schema dialect",
				SupportedSchemaDrafts,
				"external meta-schemas are not fetched",
				"2099-01",
			},
		},
		{
			name: "unpinned_json_schema_org_latest_alias",
			schema: `{
  "$schema": "https://json-schema.org/schema",
  "type": "object"
}`,
			wantReason: "unsupported-dialect",
			wantSubstrings: []string{
				"offline schema compilation refused unsupported JSON Schema dialect",
				SupportedSchemaDrafts,
				"not pinned",
			},
		},
		{
			name: "custom_external_metaschema",
			schema: `{
  "$schema": "https://schemas.example.org/widgetco/meta/v1",
  "type": "object"
}`,
			wantReason: "unresolved-reference",
			wantSubstrings: []string{
				"offline schema compilation refused a $schema or $ref that is not built in",
				SupportedSchemaDrafts,
				"nothing is fetched",
				"put shared definitions under $defs or definitions",
				"https://schemas.example.org/widgetco/meta/v1",
			},
		},
		{
			name: "external_https_ref",
			schema: `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "properties": {
    "address": { "$ref": "https://schemas.example.org/common/address.json" }
  }
}`,
			wantReason: "unresolved-reference",
			wantSubstrings: []string{
				"offline schema compilation refused a $schema or $ref that is not built in",
				SupportedSchemaDrafts,
				"nothing is fetched",
				"put shared definitions under $defs or definitions",
				"https://schemas.example.org/common/address.json",
			},
		},
		{
			name: "relative_ref_against_opaque_urn_base",
			schema: `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "$id": "urn:widgetco:order",
  "type": "object",
  "properties": {
    "line": { "$ref": "line.schema.json" }
  }
}`,
			wantReason: "unresolved-reference",
			wantSubstrings: []string{
				"offline schema compilation refused unresolved relative schema reference",
				"opaque base",
			},
		},
		{
			name: "unknown_format_keyword",
			schema: `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "properties": {
    "amount": { "type": "string", "format": "currency" }
  }
}`,
			wantReason: "unknown-format",
			wantSubstrings: []string{
				"offline schema compilation refused unsupported format keyword",
				"format assertions are enforced across all JSON Schema drafts",
				"currency",
			},
		},
		{
			name: "reserved_json_schema_org_id",
			schema: `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "$id": "https://json-schema.org/custom/widget.json",
  "type": "object"
}`,
			wantReason: "resource",
			wantSubstrings: []string{
				"offline schema compilation refused schema resource identifier",
				"json-schema.org URLs are reserved",
			},
		},
		{
			name: "draft_2020_12_array_form_items_refused",
			schema: `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "array",
  "items": [
    { "type": "string" }
  ]
}`,
			wantReason: "invalid-schema",
			wantSubstrings: []string{
				"offline schema compilation refused invalid JSON Schema definition",
			},
		},
		{
			name: "omitted_schema_draft04_boolean_exclusiveMinimum_refused",
			schema: `{
  "type": "object",
  "properties": {
    "qty": {
      "type": "number",
      "minimum": 0,
      "exclusiveMinimum": true
    }
  }
}`,
			wantReason: "invalid-schema",
			wantSubstrings: []string{
				"offline schema compilation refused invalid JSON Schema definition",
				"exclusiveMinimum",
			},
		},
		{
			name: "omitted_schema_draft04_boolean_exclusiveMaximum_refused",
			schema: `{
  "type": "object",
  "properties": {
    "qty": {
      "type": "number",
      "maximum": 100,
      "exclusiveMaximum": true
    }
  }
}`,
			wantReason: "invalid-schema",
			wantSubstrings: []string{
				"offline schema compilation refused invalid JSON Schema definition",
				"exclusiveMaximum",
			},
		},
		{
			name: "broken_local_fragment_classified_as_invalid_schema_not_external_ref",
			schema: `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "properties": {
    "item": { "$ref": "#/$defs/DoesNotExist" }
  }
}`,
			wantReason: "invalid-schema",
			wantSubstrings: []string{
				"offline schema compilation refused invalid JSON Schema definition",
			},
			notSubstrings: []string{
				"not built in",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileSchemaValidator([]byte(tc.schema))
			if err == nil {
				t.Fatal("expected schema compile error, got nil")
			}
			msg := err.Error()
			assertNoUnimplementedFlagHints(t, msg)

			var ae *schema.AdmissionError
			if !errors.As(err, &ae) {
				t.Fatalf("expected wrapped *schema.AdmissionError, got: %T (%v)", err, err)
			}
			if ae.Reason != tc.wantReason {
				t.Fatalf("AdmissionError.Reason = %q, want %q (full error: %s)", ae.Reason, tc.wantReason, msg)
			}
			for _, sub := range tc.wantSubstrings {
				if !strings.Contains(msg, sub) {
					t.Errorf("error %q missing expected substring %q", msg, sub)
				}
			}
			for _, forbidden := range tc.notSubstrings {
				if strings.Contains(msg, forbidden) {
					t.Errorf("error %q unexpectedly contained %q", msg, forbidden)
				}
			}
		})
	}
}

func TestStricterDraft202012AndFormatSemantics(t *testing.T) {
	t.Run("2020_12_keywords_and_format_assertions_enforced", func(t *testing.T) {
		raw := `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "$defs": {
    "code": { "type": "string" }
  },
  "properties": {
    "credit_card": { "type": "string" },
    "billing_address": { "type": "string" },
    "code": { "$ref": "#/$defs/code", "minLength": 4 },
    "tuple": {
      "type": "array",
      "prefixItems": [{ "type": "string" }, { "type": "integer" }]
    },
    "tags": {
      "type": "array",
      "contains": { "const": "urgent" },
      "minContains": 2
    },
    "event_time": { "type": "string", "format": "date-time" },
    "clock_time": { "type": "string", "format": "time" },
    "window": { "type": "string", "format": "duration" },
    "request_id": { "type": "string", "format": "uuid" }
  },
  "dependentRequired": {
    "credit_card": ["billing_address"]
  },
  "unevaluatedProperties": false
}`
		v, err := CompileSchemaValidator([]byte(raw))
		if err != nil {
			t.Fatalf("CompileSchemaValidator: %v", err)
		}

		// Valid instance (includes lowercase t/z RFC 3339, valid leap second on
		// UTC month-end, offset-qualified RFC 3339 time, ISO 8601 duration, and
		// uppercase UUID).
		for _, ts := range []string{"2026-12-30t12:34:56z", "2026-12-31T23:59:60Z"} {
			res, err := v.Validate(map[string]interface{}{
				"credit_card":     "4111",
				"billing_address": "100 Main St",
				"code":            "ABCD",
				"tuple":           []interface{}{"widget", 2},
				"tags":            []interface{}{"urgent", "normal", "urgent"},
				"event_time":      ts,
				"clock_time":      "10:00:00Z",
				"window":          "P3DT4H",
				"request_id":      "550E8400-E29B-41D4-A716-446655440000",
			})
			if err != nil {
				t.Fatalf("Validate(%s): %v", ts, err)
			}
			if !res.Valid {
				t.Fatalf("expected valid instance for %s, got: %+v", ts, res.Errors)
			}
		}

		invalidCases := []struct {
			name string
			doc  map[string]interface{}
		}{
			{
				name: "dependentRequired_missing_billing_address",
				doc:  map[string]interface{}{"credit_card": "4111"},
			},
			{
				name: "unevaluatedProperties_rejects_unknown_key",
				doc:  map[string]interface{}{"unexpected": true},
			},
			{
				name: "ref_sibling_minLength_enforced",
				doc:  map[string]interface{}{"code": "AB"},
			},
			{
				name: "prefixItems_second_slot_wrong_type",
				doc:  map[string]interface{}{"tuple": []interface{}{"widget", "not-int"}},
			},
			{
				name: "minContains_fewer_than_two_matches",
				doc:  map[string]interface{}{"tags": []interface{}{"urgent", "normal"}},
			},
			{
				name: "format_date_time_rejects_mid_month_leap_second",
				doc:  map[string]interface{}{"event_time": "2026-12-15T23:59:60Z"},
			},
			{
				name: "format_time_rejects_missing_utc_offset",
				doc:  map[string]interface{}{"clock_time": "10:00:00"},
			},
			{
				name: "format_duration_rejects_invalid_iso8601_duration",
				doc:  map[string]interface{}{"window": "not-a-duration"},
			},
		}
		for _, tc := range invalidCases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := v.Validate(tc.doc)
				if err != nil {
					t.Fatalf("Validate returned error: %v", err)
				}
				if res.Valid {
					t.Fatalf("expected validation failure for %s, but document passed", tc.name)
				}
			})
		}
	})

	t.Run("explicit_draft04_accepts_boolean_exclusiveMinimum_and_exclusiveMaximum", func(t *testing.T) {
		raw := `{
  "$schema": "http://json-schema.org/draft-04/schema#",
  "type": "object",
  "properties": {
    "qty": {
      "type": "number",
      "minimum": 0,
      "exclusiveMinimum": true,
      "maximum": 10,
      "exclusiveMaximum": true
    }
  }
}`
		v, err := CompileSchemaValidator([]byte(raw))
		if err != nil {
			t.Fatalf("CompileSchemaValidator(draft-04): %v", err)
		}
		if res, err := v.Validate(map[string]interface{}{"qty": 5}); err != nil || !res.Valid {
			t.Fatalf("Validate(5) = %+v, err = %v", res, err)
		}
		for _, boundary := range []int{0, 10} {
			res, err := v.Validate(map[string]interface{}{"qty": boundary})
			if err != nil {
				t.Fatalf("Validate(%d): %v", boundary, err)
			}
			if res.Valid {
				t.Fatalf("expected exclusive boundary %d to fail under Draft-04", boundary)
			}
		}
	})

	t.Run("omitted_schema_defaults_to_draft07", func(t *testing.T) {
		raw := `{
  "type": "object",
  "properties": {
    "credit_card": { "type": "string" }
  },
  "dependentRequired": {
    "credit_card": ["billing_address"]
  }
}`
		res, err := ValidateWithSchemaBytes([]byte(raw), map[string]interface{}{"credit_card": "4111"})
		if err != nil {
			t.Fatalf("ValidateWithSchemaBytes: %v", err)
		}
		if res.Dialect != "draft-07" || res.DialectSource != "defaulted" {
			t.Fatalf("Dialect = %q (%q), want draft-07 (defaulted)", res.Dialect, res.DialectSource)
		}
		if !res.Valid {
			t.Fatalf("expected Draft-07 default to ignore dependentRequired, got: %+v", res.Errors)
		}
	})

	t.Run("raw_bytes_validator_rejects_unpaired_surrogate", func(t *testing.T) {
		schemaJSON := `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"s":{"type":"string"}}}`
		badJSON := []byte(`{"s":"\uD800"}`)
		if _, err := ValidateDataWithSchemaBytes([]byte(schemaJSON), badJSON); err == nil {
			t.Fatal("expected unpaired surrogate JSON instance to be refused by raw-bytes validator")
		}
	})
}

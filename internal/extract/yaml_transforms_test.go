package extract

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBlindStringTransformEndToEndFromYAML(t *testing.T) {
	tmpDir := t.TempDir()
	inputPath := filepath.Join(tmpDir, "sample.xml")
	xmlContent := `<?xml version="1.0" encoding="UTF-8"?>
<Envelope>
  <Record>
    <Token>sensitive</Token>
    <ZeroMask>sensitive</ZeroMask>
    <Account>account789</Account>
  </Record>
</Envelope>`
	if err := os.WriteFile(inputPath, []byte(xmlContent), 0o600); err != nil {
		t.Fatalf("write xml fixture: %v", err)
	}

	extractYAML := []byte(`
record_type: blinded_record
match_selectors:
  - xpath: //Record
field_mappings:
  - output_field: token
    xpath: Token
    type: string
    transform: blind_string
    transform_params:
      mode: keep_first
      count: 1
  - output_field: zero_mask
    xpath: ZeroMask
    type: string
    transform: blind_string
    transform_params:
      mode: keep_first
      count: 0
  - output_field: account
    xpath: Account
    type: string
    transform: blind_string
    transform_params:
      mode: keep_last
      count: 2
output_schema:
  type: object
  properties:
    token:
      type: string
    zero_mask:
      type: string
    account:
      type: string
  required:
    - token
    - zero_mask
    - account
`)

	extractCfg, err := UnmarshalExtractConfigYAML(extractYAML)
	if err != nil {
		t.Fatalf("UnmarshalExtractConfigYAML: %v", err)
	}

	signature := &FileSignature{
		SignatureID:         "blind-test",
		ConfidenceThreshold: 0.2,
		MatchPatterns: []MatchPattern{
			{PatternID: "root", Selector: "/Envelope", Weight: 1.0},
		},
	}

	result := ProcessFile(inputPath, signature, extractCfg, nil, false)
	if result.Error != nil {
		t.Fatalf("ProcessFile failed: %v", result.Error)
	}
	if len(result.Records) != 1 {
		t.Fatalf("records len = %d, want 1", len(result.Records))
	}

	extractBlock, ok := result.Records[0]["extract"].(map[string]interface{})
	if !ok {
		t.Fatalf("extract block = %#v", result.Records[0]["extract"])
	}
	dataBlock, ok := extractBlock["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("data block = %#v", extractBlock["data"])
	}

	if got := dataBlock["token"]; got != "s********" {
		t.Fatalf("token = %q, want %q", got, "s********")
	}
	if got := dataBlock["zero_mask"]; got != "*********" {
		t.Fatalf("zero_mask = %q, want %q", got, "*********")
	}
	if got := dataBlock["account"]; got != "********89" {
		t.Fatalf("account = %q, want %q", got, "********89")
	}
}

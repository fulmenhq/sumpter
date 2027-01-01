package recipes

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadManifestApplyDefaults(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
`

	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	manifest, err := LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest failed: %v", err)
	}

	if manifest.Defaults.Input.IncludePattern != "*.xml" {
		t.Fatalf("expected default include pattern '*.xml', got %q", manifest.Defaults.Input.IncludePattern)
	}
	if manifest.Defaults.Output.Pattern != "extract-{}.json" {
		t.Fatalf("expected default output pattern 'extract-{}.json', got %q", manifest.Defaults.Output.Pattern)
	}
	if manifest.Defaults.Workers != 1 {
		t.Fatalf("expected default workers = 1, got %d", manifest.Defaults.Workers)
	}
}

func TestLoadManifestOutputFormatsAndParquetDefaults(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  output:
    formats: [json, parquet]
    path: outputs
    uniform_schema: true
    patterns:
      json: extract-{}.jsonl
      parquet: extract-{}.parquet
    parquet:
      compression: none
      withhold_columns: [year, site]
`

	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	manifest, err := LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest failed: %v", err)
	}
	formats, err := manifest.Defaults.Output.FormatsOrDefault()
	if err != nil {
		t.Fatalf("FormatsOrDefault: %v", err)
	}
	if got := strings.Join(formats, ","); got != "json,parquet" {
		t.Fatalf("formats = %q, want json,parquet", got)
	}
	compression, err := manifest.Defaults.Output.ParquetCompression()
	if err != nil {
		t.Fatalf("ParquetCompression: %v", err)
	}
	if compression != ParquetCompressionNone {
		t.Fatalf("compression = %q, want %q", compression, ParquetCompressionNone)
	}
	if got := strings.Join(manifest.Defaults.Output.Parquet.WithholdColumns, ","); got != "year,site" {
		t.Fatalf("withhold_columns = %q, want year,site", got)
	}
	if !manifest.Defaults.Output.UniformSchema {
		t.Fatal("uniform_schema = false, want true")
	}
}

func TestLoadManifestValueProfileConfig(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  value_profile:
    enabled: true
    max_distinct: 50
    small_cell_threshold: 3
    fields:
      - field: status
        safe_to_profile: true
        sensitivity: public
      - field: account_id
        protection_tags: [linkage_key]
`
	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	manifest, err := LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	if manifest.Defaults.ValueProfile == nil || !manifest.Defaults.ValueProfile.Enabled {
		t.Fatalf("value_profile = %#v", manifest.Defaults.ValueProfile)
	}
	if got := len(manifest.Defaults.ValueProfile.Fields); got != 2 {
		t.Fatalf("fields len = %d, want 2", got)
	}
	if manifest.Defaults.ValueProfile.MaxDistinct != 50 {
		t.Fatalf("max_distinct = %d", manifest.Defaults.ValueProfile.MaxDistinct)
	}
}

func TestLoadManifestRejectsUnknownValueProfileTag(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  value_profile:
    enabled: true
    fields:
      - field: status
        protection_tags: [not_a_real_tag]
`
	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if _, err := LoadManifest(manifestPath); err == nil {
		t.Fatal("LoadManifest accepted unknown protection_tag")
	}
}

func TestLoadManifestCadenceMetadata(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  cadence: daily-rolling
`

	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	manifest, err := LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest failed: %v", err)
	}
	if manifest.Defaults.Cadence != "daily-rolling" {
		t.Fatalf("cadence = %q, want daily-rolling", manifest.Defaults.Cadence)
	}
}

func TestLoadManifestRejectsMalformedCadence(t *testing.T) {
	tests := []string{
		"Daily-Rolling",
		"daily rolling",
		"daily!",
		"daily-",
		"daily--rolling",
	}

	for _, cadence := range tests {
		t.Run(cadence, func(t *testing.T) {
			dir := t.TempDir()
			manifestPath := filepath.Join(dir, "recipe.yaml")
			content := fmt.Sprintf(`version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  cadence: %q
`, cadence)

			if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
				t.Fatalf("failed to write manifest: %v", err)
			}

			_, err := LoadManifest(manifestPath)
			if err == nil || !strings.Contains(err.Error(), "cadence") {
				t.Fatalf("LoadManifest error = %v, want cadence validation error", err)
			}
		})
	}
}

func TestLoadManifestRejectsConflictingOutputFormatForms(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  output:
    format: json
    formats: [json, parquet]
`

	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	_, err := LoadManifest(manifestPath)
	if err == nil || !strings.Contains(err.Error(), "defaults.output.format and defaults.output.formats") {
		t.Fatalf("LoadManifest error = %v, want format/forms conflict", err)
	}
}

func TestLoadManifestRejectsConflictingOutputPatternForms(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  output:
    patterns:
      json: extract-{}.jsonl
    pattern: extract-{}.json
`

	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	_, err := LoadManifest(manifestPath)
	if err == nil || !strings.Contains(err.Error(), "defaults.output.pattern and defaults.output.patterns") {
		t.Fatalf("LoadManifest error = %v, want pattern/forms conflict", err)
	}
}

func TestLoadManifestParameters(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  parameters:
    region_id: west
    tenant_id: "1234"
  parameters_required:
    - tenant_id
  parameters_internal:
    - curated_prefixes
`

	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	manifest, err := LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest failed: %v", err)
	}
	if got := manifest.Defaults.Parameters["region_id"]; got.IsList() || got.Scalar() != "west" {
		t.Fatalf("region_id parameter = %+v, want scalar west", got)
	}
	if got := manifest.Defaults.Parameters["tenant_id"]; got.IsList() || got.Scalar() != "1234" {
		t.Fatalf("tenant_id parameter = %+v, want scalar 1234", got)
	}
	if len(manifest.Defaults.ParametersRequired) != 1 || manifest.Defaults.ParametersRequired[0] != "tenant_id" {
		t.Fatalf("parameters_required = %#v, want [tenant_id]", manifest.Defaults.ParametersRequired)
	}
	if len(manifest.Defaults.ParametersInternal) != 1 || manifest.Defaults.ParametersInternal[0] != "curated_prefixes" {
		t.Fatalf("parameters_internal = %#v, want [curated_prefixes]", manifest.Defaults.ParametersInternal)
	}
}

func TestLoadManifestRejectsDuplicateInternalParameter(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  parameters_internal:
    - curated_prefixes
    - curated_prefixes
`

	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	_, err := LoadManifest(manifestPath)
	if err == nil {
		t.Fatal("expected duplicate parameters_internal item to fail validation")
	}
	if !contains(err.Error(), "parameters_internal") {
		t.Fatalf("error %q does not mention parameters_internal", err.Error())
	}
}

func TestLoadManifestSourceExtractionCompiles(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  source_extraction:
    - id: filename-date-token
      source: filename
      pattern: '^(?P<business_date>\d{4}-\d{2}-\d{2})-.*\.xml$'
    - id: path-site-identifier
      source: relative_path
      pattern: '^sites/(?P<source_site_id>[a-z0-9-]+)/'
  source_extraction_required:
    - business_date
`

	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	manifest, err := LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest failed: %v", err)
	}
	if len(manifest.Defaults.SourceExtraction) != 2 {
		t.Fatalf("source_extraction length = %d, want 2", len(manifest.Defaults.SourceExtraction))
	}
	if manifest.Defaults.SourceExtraction[0].CompiledPattern == nil {
		t.Fatalf("source_extraction pattern was not compiled")
	}
	if len(manifest.Defaults.SourceExtractionRequired) != 1 || manifest.Defaults.SourceExtractionRequired[0] != "business_date" {
		t.Fatalf("source_extraction_required = %#v, want [business_date]", manifest.Defaults.SourceExtractionRequired)
	}
}

func TestLoadManifestRejectsDuplicateSourceCapture(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  source_extraction:
    - source: filename
      pattern: '^(?P<site_id>[a-z]+)-(?P<site_id>\d+)\.xml$'
`

	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	_, err := LoadManifest(manifestPath)
	if err == nil || !contains(err.Error(), "duplicate named capture") {
		t.Fatalf("expected duplicate named capture error, got %v", err)
	}
}

func TestLoadManifestRejectsTooManySourceCaptures(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	var pattern string
	for i := 0; i < SourceExtractionMaxCaptureNames+1; i++ {
		pattern += fmt.Sprintf("(?P<field%d>[a-z]+)", i)
	}
	content := fmt.Sprintf(`version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  source_extraction:
    - source: filename
      pattern: '%s'
`, pattern)

	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	_, err := LoadManifest(manifestPath)
	if err == nil || !contains(err.Error(), "named captures") {
		t.Fatalf("expected named capture cap error, got %v", err)
	}
}

func TestLoadManifestRejectsEmptyRequiredParameter(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  parameters_required:
    - ""
`

	if err := os.WriteFile(manifestPath, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write manifest: %v", err)
	}

	_, err := LoadManifest(manifestPath)
	if err == nil {
		t.Fatal("expected empty parameters_required item to fail schema validation")
	}
	if !contains(err.Error(), "parameters_required") {
		t.Fatalf("error %q does not mention parameters_required", err.Error())
	}
}

// TestResolvePath tests path resolution relative to workspace
func TestResolvePath(t *testing.T) {
	tests := []struct {
		name      string
		base      string
		candidate string
		want      string
	}{
		{
			name:      "empty candidate",
			base:      "/workspace",
			candidate: "",
			want:      "",
		},
		{
			name:      "absolute path unchanged",
			base:      "/workspace",
			candidate: "/absolute/path/file.yaml",
			want:      "/absolute/path/file.yaml",
		},
		{
			name:      "relative path joined",
			base:      "/workspace",
			candidate: "signature/test.yaml",
			want:      "/workspace/signature/test.yaml",
		},
		{
			name:      "nested relative path",
			base:      "/recipes/retail",
			candidate: "assets/extract/journal.yaml",
			want:      "/recipes/retail/assets/extract/journal.yaml",
		},
		{
			name:      "single file",
			base:      "/workspace",
			candidate: "config.yaml",
			want:      "/workspace/config.yaml",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ResolvePath(tt.base, tt.candidate)
			if got != tt.want {
				t.Errorf("ResolvePath(%q, %q) = %q, want %q", tt.base, tt.candidate, got, tt.want)
			}
		})
	}
}

// TestOpenRelativeFile tests secure file opening within workspace
func TestOpenRelativeFile(t *testing.T) {
	tmpDir := t.TempDir()

	// Create test files
	testFile := filepath.Join(tmpDir, "test.txt")
	if err := os.WriteFile(testFile, []byte("test content"), 0o600); err != nil {
		t.Fatalf("failed to create test file: %v", err)
	}

	subdir := filepath.Join(tmpDir, "subdir")
	if err := os.Mkdir(subdir, 0o755); err != nil {
		t.Fatalf("failed to create subdir: %v", err)
	}
	nestedFile := filepath.Join(subdir, "nested.txt")
	if err := os.WriteFile(nestedFile, []byte("nested content"), 0o600); err != nil {
		t.Fatalf("failed to create nested file: %v", err)
	}

	tests := []struct {
		name      string
		base      string
		candidate string
		wantErr   bool
		errMsg    string
	}{
		{
			name:      "open file in workspace",
			base:      tmpDir,
			candidate: "test.txt",
			wantErr:   false,
		},
		{
			name:      "open nested file",
			base:      tmpDir,
			candidate: "subdir/nested.txt",
			wantErr:   false,
		},
		{
			name:      "empty path",
			base:      tmpDir,
			candidate: "",
			wantErr:   true,
			errMsg:    "empty path",
		},
		{
			name:      "path escape with ..",
			base:      tmpDir,
			candidate: "../../../etc/passwd",
			wantErr:   true,
			errMsg:    "escapes workspace",
		},
		{
			name:      "nonexistent file",
			base:      tmpDir,
			candidate: "does-not-exist.txt",
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file, err := OpenRelativeFile(tt.base, tt.candidate)
			if (err != nil) != tt.wantErr {
				t.Errorf("OpenRelativeFile() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if err != nil && tt.errMsg != "" {
				if !contains(err.Error(), tt.errMsg) {
					t.Errorf("error message %q does not contain %q", err.Error(), tt.errMsg)
				}
			}

			if file != nil {
				_ = file.Close() // Clean up
			}
		})
	}
}

// TestListAssets tests asset path collection from manifest
func TestListAssets(t *testing.T) {
	tests := []struct {
		name     string
		manifest *Manifest
		base     string
		want     []string
	}{
		{
			name: "all assets populated",
			manifest: &Manifest{
				Assets: Assets{
					Signature:  "sig/test.yaml",
					Extract:    "extract/test.yaml",
					Validation: "validation/rules.yaml",
					Retrieve:   "retrieve/config.yaml",
					Extras:     []string{"docs/readme.md", "scripts/process.sh"},
				},
			},
			base: "/workspace",
			want: []string{
				"/workspace/sig/test.yaml",
				"/workspace/extract/test.yaml",
				"/workspace/validation/rules.yaml",
				"/workspace/retrieve/config.yaml",
				"/workspace/docs/readme.md",
				"/workspace/scripts/process.sh",
			},
		},
		{
			name: "only required assets",
			manifest: &Manifest{
				Assets: Assets{
					Signature: "signature.yaml",
					Extract:   "extract.yaml",
				},
			},
			base: "/base",
			want: []string{
				"/base/signature.yaml",
				"/base/extract.yaml",
			},
		},
		{
			name: "empty strings ignored",
			manifest: &Manifest{
				Assets: Assets{
					Signature:  "sig.yaml",
					Extract:    "ext.yaml",
					Validation: "",
					Retrieve:   "  ",
					Extras:     []string{"", "  ", "valid.txt"},
				},
			},
			base: "/test",
			want: []string{
				"/test/sig.yaml",
				"/test/ext.yaml",
				"/test/valid.txt",
			},
		},
		{
			name: "no extras",
			manifest: &Manifest{
				Assets: Assets{
					Signature: "s.yaml",
					Extract:   "e.yaml",
					Extras:    nil,
				},
			},
			base: "/workspace",
			want: []string{
				"/workspace/s.yaml",
				"/workspace/e.yaml",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.manifest.ListAssets(tt.base)

			if len(got) != len(tt.want) {
				t.Fatalf("ListAssets() returned %d assets, want %d\nGot: %v\nWant: %v",
					len(got), len(tt.want), got, tt.want)
			}

			for i, wantPath := range tt.want {
				if got[i] != wantPath {
					t.Errorf("asset[%d] = %q, want %q", i, got[i], wantPath)
				}
			}
		})
	}
}

// TestWorkspaceFilesystem tests fs.FS creation
func TestWorkspaceFilesystem(t *testing.T) {
	tmpDir := t.TempDir()

	// Create test file
	testFile := filepath.Join(tmpDir, "test.txt")
	if err := os.WriteFile(testFile, []byte("test"), 0o600); err != nil {
		t.Fatalf("failed to create test file: %v", err)
	}

	fsys, err := WorkspaceFilesystem(tmpDir)
	if err != nil {
		t.Fatalf("WorkspaceFilesystem() error = %v", err)
	}

	if fsys == nil {
		t.Fatal("expected fs.FS, got nil")
	}

	// Verify we can read from the filesystem
	data, err := fs.ReadFile(fsys, "test.txt")
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}

	if string(data) != "test" {
		t.Errorf("file content = %q, want 'test'", string(data))
	}
}

// TestManifestValidation tests validation error cases
func TestManifestValidation(t *testing.T) {
	tests := []struct {
		name         string
		manifestYAML string
		wantErr      bool
		errContains  string
	}{
		{
			name: "missing version",
			manifestYAML: `kind: extract
id: test_recipe
assets:
  signature: sig.yaml
  extract: ext.yaml`,
			wantErr:     true,
			errContains: "missing required property 'version'",
		},
		{
			name: "invalid version",
			manifestYAML: `version: recipe/v99.99.99
kind: extract
id: test_recipe
assets:
  signature: sig.yaml
  extract: ext.yaml`,
			wantErr:     true,
			errContains: "version",
		},
		{
			name: "missing id",
			manifestYAML: `version: recipe/v0.1.0
kind: extract
assets:
  signature: sig.yaml
  extract: ext.yaml`,
			wantErr:     true,
			errContains: "missing required property 'id'",
		},
		{
			name: "invalid kind",
			manifestYAML: `version: recipe/v0.1.0
kind: invalid_kind
id: test_recipe
assets:
  signature: sig.yaml
  extract: ext.yaml`,
			wantErr:     true,
			errContains: "kind",
		},
		{
			name: "extract missing signature",
			manifestYAML: `version: recipe/v0.1.0
kind: extract
id: test_recipe
assets:
  extract: ext.yaml`,
			wantErr:     true,
			errContains: "signature is required",
		},
		{
			name: "extract missing extract asset",
			manifestYAML: `version: recipe/v0.1.0
kind: extract
id: test_recipe
assets:
  signature: sig.yaml`,
			wantErr:     true,
			errContains: "extract is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			manifestPath := filepath.Join(tmpDir, "recipe.yaml")

			if err := os.WriteFile(manifestPath, []byte(tt.manifestYAML), 0o644); err != nil {
				t.Fatalf("failed to write manifest: %v", err)
			}

			_, err := LoadManifest(manifestPath)
			if (err != nil) != tt.wantErr {
				t.Errorf("LoadManifest() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if err != nil && tt.errContains != "" {
				if !contains(err.Error(), tt.errContains) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errContains)
				}
			}
		})
	}
}

// TestContentVersionAndOwnerRole exercises ADR-0006 v3 PR-A.1/A.2 behavior:
// the schema must accept the new `content_version` and `owners[].role`
// fields (verifying PR-A.3 schema landed correctly), and the validate
// logic must route missing/valid/invalid content_version per spec.
func TestContentVersionAndOwnerRole(t *testing.T) {
	tests := []struct {
		name             string
		manifestYAML     string
		wantErr          bool
		errContains      string
		wantContentVer   string
		wantWarningCount int
		wantOwnerRole    string
	}{
		{
			name: "valid semver content_version and owner role pass cleanly",
			manifestYAML: `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "1.2.3"
owners:
  - name: "Test Author"
    contact: "test@example.com"
    role: "india-devlead"
assets:
  signature: sig.yaml
  extract: ext.yaml`,
			wantErr:          false,
			wantContentVer:   "1.2.3",
			wantWarningCount: 0,
			wantOwnerRole:    "india-devlead",
		},
		{
			name: "missing content_version warns but does not error",
			manifestYAML: `version: recipe/v0.1.0
kind: extract
id: test_recipe
owners:
  - name: "Test Author"
assets:
  signature: sig.yaml
  extract: ext.yaml`,
			wantErr:          false,
			wantContentVer:   UnversionedContent,
			wantWarningCount: 1,
		},
		{
			name: "invalid semver content_version is a hard error",
			manifestYAML: `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "not-a-semver"
assets:
  signature: sig.yaml
  extract: ext.yaml`,
			wantErr:     true,
			errContains: "content_version",
		},
		{
			name: "owner without role still validates",
			manifestYAML: `version: recipe/v0.1.0
kind: extract
id: test_recipe
content_version: "0.0.1"
owners:
  - name: "Anonymous"
assets:
  signature: sig.yaml
  extract: ext.yaml`,
			wantErr:        false,
			wantContentVer: "0.0.1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			manifestPath := filepath.Join(tmpDir, "recipe.yaml")
			if err := os.WriteFile(manifestPath, []byte(tt.manifestYAML), 0o644); err != nil {
				t.Fatalf("failed to write manifest: %v", err)
			}

			m, err := LoadManifest(manifestPath)
			if (err != nil) != tt.wantErr {
				t.Fatalf("LoadManifest() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				if tt.errContains != "" && !contains(err.Error(), tt.errContains) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errContains)
				}
				return
			}

			if tt.wantContentVer != "" && m.ContentVersion != tt.wantContentVer {
				t.Errorf("ContentVersion = %q, want %q", m.ContentVersion, tt.wantContentVer)
			}
			if len(m.Warnings) != tt.wantWarningCount {
				t.Errorf("Warnings count = %d, want %d (got %v)",
					len(m.Warnings), tt.wantWarningCount, m.Warnings)
			}
			if tt.wantOwnerRole != "" {
				if len(m.Owners) == 0 || m.Owners[0].Role != tt.wantOwnerRole {
					t.Errorf("Owner[0].Role = %v, want %q", m.Owners, tt.wantOwnerRole)
				}
			}
		})
	}
}

// Helper function to check if string contains substring
func contains(s, substr string) bool {
	return len(s) > 0 && len(substr) > 0 && (s == substr || len(s) >= len(substr) && findSubstring(s, substr))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func loadManifestWithInput(t *testing.T, input string) (*Manifest, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "recipe.yaml")
	content := `version: recipe/v0.1.0
kind: extract
id: test_recipe
assets:
  signature: signature/test-signature.yaml
  extract: extract/test-extract.yaml
defaults:
  input:
` + input
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	return LoadManifest(path)
}

func TestLoadManifestInputFormat(t *testing.T) {
	for _, tc := range []struct {
		name, input, wantPattern, errPart string
	}{
		{name: "json default pattern", input: "    format: json\n", wantPattern: "*.json"},
		{name: "xml default pattern", input: "    format: xml\n", wantPattern: "*.xml"},
		{name: "explicit pattern wins", input: "    format: json\n    include_pattern: \"*.txt\"\n", wantPattern: "*.txt"},
		{name: "ndjson default pattern", input: "    format: ndjson\n", wantPattern: "*.ndjson"},
		{name: "ndjson explicit pattern wins", input: "    format: ndjson\n    include_pattern: \"*.jsonl\"\n", wantPattern: "*.jsonl"},
		{name: "unknown token", input: "    format: csv\n", errPart: "defaults.input.format"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := loadManifestWithInput(t, tc.input)
			if tc.errPart != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errPart) {
					t.Fatalf("error = %v, want containing %q", err, tc.errPart)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadManifest: %v", err)
			}
			if m.Defaults.Input.IncludePattern != tc.wantPattern {
				t.Fatalf("include pattern = %q, want %q", m.Defaults.Input.IncludePattern, tc.wantPattern)
			}
		})
	}
}

func TestWriteAndUnmarshalManifestYAMLRoundTripAndStrictness(t *testing.T) {
	src := &Manifest{
		Version:     "recipe/v0.1.0",
		Kind:        "extract",
		ID:          "strict_test",
		DisplayName: "Strict Test",
		Assets: Assets{
			Signature: "signature/sig.yaml",
			Extract:   "extract/ext.yaml",
		},
		Defaults: Defaults{
			Parameters: map[string]ParamValue{
				"env":     ScalarParam("prod"),
				"regions": ListParam([]string{"us-east-1", "eu-west-1"}),
			},
		},
	}

	var buf bytes.Buffer
	if err := WriteManifestYAML(&buf, src); err != nil {
		t.Fatalf("WriteManifestYAML failed: %v", err)
	}

	decoded, err := UnmarshalManifestYAML(buf.Bytes())
	if err != nil {
		t.Fatalf("UnmarshalManifestYAML failed: %v\nYAML:\n%s", err, buf.String())
	}
	if got := decoded.Defaults.Parameters["env"].Scalar(); got != "prod" {
		t.Fatalf("env default = %q, want prod", got)
	}
	if got := decoded.Defaults.Parameters["regions"].List(); len(got) != 2 || got[0] != "us-east-1" || got[1] != "eu-west-1" {
		t.Fatalf("regions default = %v, want [us-east-1 eu-west-1]", got)
	}

	// Unknown field and YAML 1.1 boolean words on bool fields must be rejected.
	for name, bad := range map[string]string{
		"unknown_field": "version: recipe/v0.1.0\nkind: extract\nid: bad\nextra_key: 1\nassets:\n  signature: s.yaml\n  extract: e.yaml\n",
		"yaml11_bool":   "version: recipe/v0.1.0\nkind: extract\nid: bad\nassets:\n  signature: s.yaml\n  extract: e.yaml\ndefaults:\n  progress: yes\n",
	} {
		if _, err := UnmarshalManifestYAML([]byte(bad)); err == nil {
			t.Fatalf("%s: expected error, got nil", name)
		}
	}
}

package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestOfflineCLIHelperProcess runs the real Sumpter Cobra CLI inside a fresh
// child OS process (via os.Executable()) so HTTP_PROXY/HTTPS_PROXY environment
// variables, package init() hooks, and Linux connect() syscall tracers observe
// genuine subprocess startup without requiring `go` on $PATH.
func TestOfflineCLIHelperProcess(t *testing.T) {
	if os.Getenv("SUMPTER_TEST_CLI_HELPER") != "1" {
		return
	}
	cliArgs := []string{os.Args[0]}
	for i, arg := range os.Args {
		if arg == "--" {
			cliArgs = append(cliArgs, os.Args[i+1:]...)
			break
		}
	}
	os.Args = cliArgs
	if err := Execute(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

func offlineCLIHelperInvocation(t *testing.T, sumpterArgs ...string) (exe string, fullArgs []string) {
	t.Helper()
	selfExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	args := make([]string, 0, len(sumpterArgs)+2)
	args = append(args, "-test.run=^TestOfflineCLIHelperProcess$", "--")
	args = append(args, sumpterArgs...)
	return selfExe, args
}

type blackholeServer struct {
	ln         net.Listener
	accepted   atomic.Int64
	mu         sync.Mutex
	closed     bool
	conns      []net.Conn
	acceptDone chan struct{}
	closeOnce  sync.Once
}

// startBlackholeServer opens a local TCP listener that accepts connections and
// holds them open without ever sending bytes until Close is called.
func startBlackholeServer(t *testing.T) *blackholeServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen blackhole: %v", err)
	}
	s := &blackholeServer{
		ln:         ln,
		acceptDone: make(chan struct{}),
	}
	go func() {
		defer close(s.acceptDone)
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			// Always record every accepted connection before checking closed so
			// shutdown interleaving cannot discard connection evidence.
			s.accepted.Add(1)
			s.mu.Lock()
			if s.closed {
				s.mu.Unlock()
				_ = conn.Close()
				continue
			}
			s.conns = append(s.conns, conn)
			s.mu.Unlock()
		}
	}()
	t.Cleanup(s.Close)
	return s
}

func (s *blackholeServer) ProxyURL() string {
	return "http://" + s.ln.Addr().String()
}

func (s *blackholeServer) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		_ = s.ln.Close()
		<-s.acceptDone
		s.mu.Lock()
		for _, c := range s.conns {
			_ = c.Close()
		}
		s.conns = nil
		s.mu.Unlock()
	})
}

func (s *blackholeServer) CloseAndCount() int64 {
	s.Close()
	return s.accepted.Load()
}

func TestBlackholeServerCountsAcceptedConnBeforeClose(t *testing.T) {
	s := startBlackholeServer(t)
	conn, err := net.DialTimeout("tcp", s.ln.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("DialTimeout: %v", err)
	}
	defer func() { _ = conn.Close() }()

	// Wait briefly for the kernel/accept loop to complete the handshake, then
	// close immediately and confirm evidence is retained.
	deadline := time.Now().Add(2 * time.Second)
	for s.accepted.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := s.CloseAndCount(); got != 1 {
		t.Fatalf("CloseAndCount() = %d, want 1", got)
	}
}

func closedLocalProxyURL(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate closed port: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return "http://" + addr
}

func proxyEnv(homeDir, proxyURL string) []string {
	base := make([]string, 0, len(os.Environ())+11)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		upperKey := strings.ToUpper(key)
		if strings.HasPrefix(upperKey, "SUMPTER_") {
			continue
		}
		switch upperKey {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
			"GONEAT_OFFLINE_SCHEMA_VALIDATION":
			continue
		}
		base = append(base, kv)
	}
	if homeDir != "" {
		base = append(base,
			"SUMPTER_HOME="+homeDir,
			"SUMPTER_WORKDIR="+filepath.Join(homeDir, "work"),
		)
	}
	if proxyURL != "" {
		base = append(base,
			"HTTP_PROXY="+proxyURL,
			"HTTPS_PROXY="+proxyURL,
			"http_proxy="+proxyURL,
			"https_proxy="+proxyURL,
			"ALL_PROXY="+proxyURL,
			"NO_PROXY=",
			"no_proxy=",
		)
	}
	return base
}

func runSumpterCLI(t *testing.T, env []string, sumpterArgs ...string) (string, error) {
	t.Helper()
	// Generous CI-safe timeout so slow runners do not flake; a stalling network
	// call against the blackhole proxy would still hit this deadline and fail.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	exe, fullArgs := offlineCLIHelperInvocation(t, sumpterArgs...)
	cmd := exec.CommandContext(ctx, exe, fullArgs...) // #nosec G204 -- controlled self test executable and arguments
	childEnv := make([]string, 0, len(env)+1)
	childEnv = append(childEnv, env...)
	childEnv = append(childEnv, "SUMPTER_TEST_CLI_HELPER=1")
	cmd.Env = childEnv
	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined
	err := cmd.Run()
	return combined.String(), err
}

func writeSyntheticWidgetFixture(t *testing.T, rootDir string, schemaURI string, extraPropertyYAML string) (recipeDir, sigPath, extPath, inputPath, cfgPath string) {
	t.Helper()
	recipeDir = filepath.Join(rootDir, "recipe")
	sigDir := filepath.Join(recipeDir, "signature")
	extDir := filepath.Join(recipeDir, "extract")
	for _, d := range []string{sigDir, extDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	sigPath = filepath.Join(sigDir, "widget-signature.yaml")
	sigYAML := `format_type: xml
description: "WidgetCo offline validation fixture"
confidence_threshold: 0.8
match_patterns:
  - pattern_id: root_orders
    selector: "/Orders/Order"
    weight: 1.0
`
	if err := os.WriteFile(sigPath, []byte(sigYAML), 0o600); err != nil {
		t.Fatalf("write signature: %v", err)
	}

	schemaHeader := ""
	if schemaURI != "" {
		schemaHeader = `  $schema: "` + schemaURI + `"` + "\n"
	}
	extPath = filepath.Join(extDir, "widget-extract.yaml")
	extYAML := `record_type: widget_order
match_selectors:
  - xpath: "//Order"
field_mappings:
  - output_field: order_id
    xpath: "@id"
    type: string
  - output_field: quantity
    xpath: "Quantity"
    type: integer
output_schema:
` + schemaHeader + `  type: object
  properties:
    order_id:
      type: string
    quantity:
      type: integer
` + extraPropertyYAML + `  required:
    - order_id
    - quantity
`
	if err := os.WriteFile(extPath, []byte(extYAML), 0o600); err != nil {
		t.Fatalf("write extract: %v", err)
	}

	manifestYAML := `version: "recipe/v0.1.0"
kind: "extract"
id: widgetco_offline_test
display_name: "WidgetCo Offline Schema Test"
created_at: "2026-12-30T00:00:00Z"
content_version: "0.1.0"
description: "Synthetic recipe verifying offline JSON Schema validation"
assets:
  signature: signature/widget-signature.yaml
  extract: extract/widget-extract.yaml
defaults:
  workers: 1
  progress: false
`
	if err := os.WriteFile(filepath.Join(recipeDir, "recipe.yaml"), []byte(manifestYAML), 0o600); err != nil {
		t.Fatalf("write recipe.yaml: %v", err)
	}

	inputPath = filepath.Join(rootDir, "orders.xml")
	xmlDoc := `<?xml version="1.0" encoding="UTF-8"?>
<Orders>
  <Order id="ORD-100"><Quantity>4</Quantity></Order>
  <Order id="ORD-200"><Quantity>9</Quantity></Order>
</Orders>
`
	if err := os.WriteFile(inputPath, []byte(xmlDoc), 0o600); err != nil {
		t.Fatalf("write orders.xml: %v", err)
	}

	cfgPath = filepath.Join(rootDir, "sumpter.yaml")
	mainCfgYAML := `version: config/v0.1.0
logging:
  level: info
  format: pretty
pii:
  mode: safe
  safe_only: true
paths:
  output_dir: output
`
	if err := os.WriteFile(cfgPath, []byte(mainCfgYAML), 0o600); err != nil {
		t.Fatalf("write sumpter.yaml: %v", err)
	}

	return recipeDir, sigPath, extPath, inputPath, cfgPath
}

type normalizedExtractedRecord struct {
	RecordNum int                    `json:"record_num"`
	Data      map[string]interface{} `json:"data"`
}

func readNormalizedExtractedRecords(t *testing.T, outDir string) []normalizedExtractedRecord {
	t.Helper()
	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", outDir, err)
	}
	var recordFiles []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == "manifest.json" || name == "dispositions.json" || name == "failures.json" {
			continue
		}
		if strings.HasSuffix(name, ".ndjson") || strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".jsonl") {
			recordFiles = append(recordFiles, filepath.Join(outDir, name))
		}
	}
	if len(recordFiles) != 1 {
		t.Fatalf("expected 1 extracted output file in %s, found %v", outDir, recordFiles)
	}

	raw, err := os.ReadFile(recordFiles[0]) // #nosec G304 -- test temp output path
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", recordFiles[0], err)
	}

	var envelopes []map[string]interface{}
	trimmed := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trimmed, []byte("[")) {
		if err := json.Unmarshal(trimmed, &envelopes); err != nil {
			t.Fatalf("unmarshal JSON array records: %v", err)
		}
	} else {
		for _, line := range bytes.Split(trimmed, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			var env map[string]interface{}
			if err := json.Unmarshal(line, &env); err != nil {
				t.Fatalf("unmarshal NDJSON record: %v", err)
			}
			envelopes = append(envelopes, env)
		}
	}

	out := make([]normalizedExtractedRecord, 0, len(envelopes))
	for _, env := range envelopes {
		rt, _ := env["_runtime"].(map[string]interface{})
		recNumFloat, _ := rt["record_num"].(float64)
		ext, _ := env["extract"].(map[string]interface{})
		data, _ := ext["data"].(map[string]interface{})
		out = append(out, normalizedExtractedRecord{
			RecordNum: int(recNumFloat),
			Data:      data,
		})
	}
	return out
}

func TestOfflineSchemaValidationBlackholeRefusedAndParity(t *testing.T) {
	blackhole := startBlackholeServer(t)
	refusedProxy := closedLocalProxyURL(t)
	homeDir := t.TempDir()

	dialects := []struct {
		name      string
		schemaURI string
	}{
		{name: "no_dialect_default_draft07", schemaURI: ""},
		{name: "draft_04", schemaURI: "http://json-schema.org/draft-04/schema#"},
		{name: "draft_06", schemaURI: "http://json-schema.org/draft-06/schema#"},
		{name: "draft_07", schemaURI: "http://json-schema.org/draft-07/schema#"},
		{name: "draft_2019_09", schemaURI: "https://json-schema.org/draft/2019-09/schema"},
		{name: "draft_2020_12", schemaURI: "https://json-schema.org/draft/2020-12/schema"},
	}

	baseRoot := t.TempDir()
	_, _, _, _, cfgPath := writeSyntheticWidgetFixture(t, baseRoot, "https://json-schema.org/draft/2020-12/schema", "")

	for _, mode := range []struct {
		name string
		env  []string
	}{
		{name: "normal_env", env: proxyEnv(homeDir, "")},
		{name: "refused_proxy", env: proxyEnv(homeDir, refusedProxy)},
		{name: "blackhole_proxy", env: proxyEnv(homeDir, blackhole.ProxyURL())},
	} {
		t.Run("version_and_validate_"+mode.name, func(t *testing.T) {
			if out, err := runSumpterCLI(t, mode.env, "version"); err != nil {
				t.Fatalf("version (%s) failed: %v\n%s", mode.name, err, out)
			}
			if out, err := runSumpterCLI(t, mode.env, "validate", cfgPath); err != nil {
				t.Fatalf("validate (%s) failed: %v\n%s", mode.name, err, out)
			}
		})
	}

	expectedRecords := []normalizedExtractedRecord{
		{RecordNum: 1, Data: map[string]interface{}{"order_id": "ORD-100", "quantity": float64(4)}},
		{RecordNum: 2, Data: map[string]interface{}{"order_id": "ORD-200", "quantity": float64(9)}},
	}

	for _, d := range dialects {
		t.Run("extract_parity_"+d.name, func(t *testing.T) {
			dir := t.TempDir()
			recipeDir, _, _, inputPath, _ := writeSyntheticWidgetFixture(t, dir, d.schemaURI, "")

			normalOut := filepath.Join(dir, "out-normal")
			if out, err := runSumpterCLI(t, proxyEnv(homeDir, ""),
				"recipes", "run", "extract", recipeDir,
				"--files", inputPath,
				"--output-path", normalOut,
				"--format", "ndjson",
			); err != nil {
				t.Fatalf("normal extract (%s) failed: %v\n%s", d.name, err, out)
			}

			refusedOut := filepath.Join(dir, "out-refused")
			if out, err := runSumpterCLI(t, proxyEnv(homeDir, refusedProxy),
				"recipes", "run", "extract", recipeDir,
				"--files", inputPath,
				"--output-path", refusedOut,
				"--format", "ndjson",
			); err != nil {
				t.Fatalf("refused-proxy extract (%s) failed: %v\n%s", d.name, err, out)
			}

			blackholeOut := filepath.Join(dir, "out-blackhole")
			if out, err := runSumpterCLI(t, proxyEnv(homeDir, blackhole.ProxyURL()),
				"recipes", "run", "extract", recipeDir,
				"--files", inputPath,
				"--output-path", blackholeOut,
				"--format", "ndjson",
			); err != nil {
				t.Fatalf("blackhole-proxy extract (%s) failed: %v\n%s", d.name, err, out)
			}

			normalRecs := readNormalizedExtractedRecords(t, normalOut)
			refusedRecs := readNormalizedExtractedRecords(t, refusedOut)
			blackholeRecs := readNormalizedExtractedRecords(t, blackholeOut)

			if !reflect.DeepEqual(normalRecs, expectedRecords) {
				t.Fatalf("normal records = %+v, want %+v", normalRecs, expectedRecords)
			}
			if !reflect.DeepEqual(refusedRecs, normalRecs) {
				t.Fatalf("refused-proxy records %+v != normal records %+v", refusedRecs, normalRecs)
			}
			if !reflect.DeepEqual(blackholeRecs, normalRecs) {
				t.Fatalf("blackhole-proxy records %+v != normal records %+v", blackholeRecs, normalRecs)
			}
		})
	}

	if got := blackhole.CloseAndCount(); got != 0 {
		t.Fatalf("blackhole proxy accepted %d connection(s), want 0", got)
	}
}

func TestOfflineSchemaRefusalCLIDryRunAndExtract(t *testing.T) {
	blackhole := startBlackholeServer(t)
	homeDir := t.TempDir()
	env := proxyEnv(homeDir, blackhole.ProxyURL())

	cases := []struct {
		name              string
		schemaURI         string
		extraPropertyYAML string
		wantSubstrings    []string
	}{
		{
			name:      "unknown_draft_refused",
			schemaURI: "https://json-schema.org/draft/2099-01/schema",
			wantSubstrings: []string{
				"offline schema compilation refused unsupported JSON Schema dialect",
				"draft-04, draft-06, draft-07, 2019-09, 2020-12",
			},
		},
		{
			name:      "unpinned_latest_schema_alias_refused",
			schemaURI: "https://json-schema.org/schema",
			wantSubstrings: []string{
				"offline schema compilation refused unsupported JSON Schema dialect",
				"not pinned",
			},
		},
		{
			name:      "custom_external_metaschema_refused",
			schemaURI: "https://schemas.example.org/widgetco/meta/v1",
			wantSubstrings: []string{
				"offline schema compilation refused a $schema or $ref that is not built in",
				"https://schemas.example.org/widgetco/meta/v1",
			},
		},
		{
			name:      "external_ref_refused",
			schemaURI: "https://json-schema.org/draft/2020-12/schema",
			extraPropertyYAML: `    shipping:
      $ref: "https://schemas.example.org/common/shipping.json"
`,
			wantSubstrings: []string{
				"offline schema compilation refused a $schema or $ref that is not built in",
				"put shared definitions under $defs or definitions",
				"https://schemas.example.org/common/shipping.json",
			},
		},
		{
			name:      "unknown_format_refused_on_dry_run",
			schemaURI: "https://json-schema.org/draft/2020-12/schema",
			extraPropertyYAML: `    price:
      type: string
      format: currency
`,
			wantSubstrings: []string{
				"offline schema compilation refused unsupported format keyword",
				"currency",
			},
		},
		{
			name:      "draft_2020_12_array_items_refused_on_dry_run",
			schemaURI: "https://json-schema.org/draft/2020-12/schema",
			extraPropertyYAML: `    tuple_values:
      type: array
      items:
        - type: string
`,
			wantSubstrings: []string{
				"offline schema compilation refused invalid JSON Schema definition",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			recipeDir, sigPath, extPath, inputPath, _ := writeSyntheticWidgetFixture(t, dir, tc.schemaURI, tc.extraPropertyYAML)

			// 1. Pre-upgrade check documented for consumers: extract files --dry-run
			dryOut, dryErr := runSumpterCLI(t, env,
				"extract", "files",
				"--signature-config-path", sigPath,
				"--extract-config-path", extPath,
				"--files", inputPath,
				"--dry-run",
			)
			if dryErr == nil {
				t.Fatalf("expected extract files --dry-run failure for %s, got exit 0:\n%s", tc.name, dryOut)
			}
			for _, sub := range tc.wantSubstrings {
				if !strings.Contains(dryOut, sub) {
					t.Errorf("dry-run output missing %q:\n%s", sub, dryOut)
				}
			}
			for _, forbidden := range []string{"--allow-", "--schema-"} {
				if strings.Contains(dryOut, forbidden) {
					t.Errorf("dry-run output mentions unimplemented flag prefix %q:\n%s", forbidden, dryOut)
				}
			}

			// 2. Full recipe extraction also fails closed without touching network.
			runOut, runErr := runSumpterCLI(t, env,
				"recipes", "run", "extract", recipeDir,
				"--files", inputPath,
				"--output-path", filepath.Join(dir, "out"),
			)
			if runErr == nil {
				t.Fatalf("expected recipes run extract failure for %s, got exit 0:\n%s", tc.name, runOut)
			}
			for _, sub := range tc.wantSubstrings {
				if !strings.Contains(runOut, sub) {
					t.Errorf("full-run output missing %q:\n%s", sub, runOut)
				}
			}
		})
	}

	if got := blackhole.CloseAndCount(); got != 0 {
		t.Fatalf("blackhole proxy accepted %d connection(s) during refusal tests, want 0", got)
	}
}

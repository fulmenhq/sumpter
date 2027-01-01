package dsl

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/3leaps/yamlprims/yaml"
	"github.com/fulmenhq/sumpter/internal/yamlcodec"
)

func TestFailurePolicy_OmittedFailOnFatal_DefaultsTrue(t *testing.T) {
	var policy FailurePolicy
	if err := UnmarshalFailurePolicyYAML([]byte("{}"), &policy); err != nil {
		t.Fatalf("UnmarshalFailurePolicyYAML failed: %v", err)
	}

	policy.ApplyDefaults()

	if !policy.FailOnFatal {
		t.Fatal("FailOnFatal = false, want true for omitted field")
	}
	if !policy.HaltOnFirstFatal {
		t.Fatal("HaltOnFirstFatal = false, want true for omitted field")
	}
}

func TestFailurePolicy_ExplicitFailOnFatalFalse_RespectsOverride(t *testing.T) {
	var policy FailurePolicy
	if err := UnmarshalFailurePolicyYAML([]byte("fail_on_fatal: false\nhalt_on_first_fatal: false\n"), &policy); err != nil {
		t.Fatalf("UnmarshalFailurePolicyYAML failed: %v", err)
	}

	policy.ApplyDefaults()

	if policy.FailOnFatal {
		t.Fatal("FailOnFatal = true, want explicit false override")
	}
	if policy.HaltOnFirstFatal {
		t.Fatal("HaltOnFirstFatal = true, want explicit false override")
	}
}

func TestValidationSeverity_EmptyString_DefaultsError(t *testing.T) {
	result := ValidationResult{
		Result:   "fail",
		Severity: "",
	}
	runtime := NewValidationRuntime()
	runtime.AddValidationResult(result)

	summary := runtime.GetQualitySummary()
	if summary.Errors != 1 {
		t.Fatalf("Errors = %d, want 1 for empty severity", summary.Errors)
	}
}

func TestShouldFailExtraction_OmittedFailurePolicy_FailsOnFatal(t *testing.T) {
	runtime := NewValidationRuntime()
	runtime.AddValidationResult(ValidationResult{
		Result:   "fail",
		Severity: "fatal",
	})

	shouldFail, err := runtime.ShouldFailExtraction(FailurePolicy{})
	if !shouldFail {
		t.Fatalf("ShouldFailExtraction = false, want true; err=%v", err)
	}
	if err == nil {
		t.Fatal("ShouldFailExtraction error = nil, want fatal validation error")
	}
}

func TestSchemaRuntimeParity_FailurePolicyDefaults(t *testing.T) {
	schema := readExtractSchema(t)
	validationMetadata := mustMappingChild(t, schema, "properties", "validation_metadata", "properties")
	failurePolicy := mustMappingChild(t, validationMetadata, "failure_policy", "properties")

	policy := FailurePolicy{}
	policy.ApplyDefaults()

	assertBoolDefaultMatches(t, failurePolicy, "fail_on_fatal", policy.FailOnFatal)
	assertBoolDefaultMatches(t, failurePolicy, "halt_on_first_fatal", policy.HaltOnFirstFatal)
}

func TestSchemaRuntimeParity_ValidationSeverityDefault(t *testing.T) {
	schema := readExtractSchema(t)
	validationMetadata := mustMappingChild(t, schema, "properties", "validation_metadata", "properties")
	validations := mustMappingChild(t, validationMetadata, "validations", "items", "properties")
	severity := mustMappingChild(t, validations, "severity")
	defaultNode := mustDirectMappingChild(t, severity, "default")

	got := normalizeValidationSeverity("")
	schemaDefault, ok := defaultNode.Value().AsStr()
	if !ok {
		t.Fatalf("default node kind = %s, want string", defaultNode.Value().KindName())
	}
	if got != schemaDefault {
		t.Fatalf("runtime validation severity default = %q, schema default = %q", got, schemaDefault)
	}
}

func TestSchemaRuntimeParity_AggregationToleranceDefault(t *testing.T) {
	schema := readExtractSchema(t)
	validationMetadata := mustMappingChild(t, schema, "properties", "validation_metadata", "properties")
	aggregations := mustMappingChild(t, validationMetadata, "aggregations", "items", "properties")
	tolerance := mustMappingChild(t, aggregations, "tolerance")
	defaultNode := mustDirectMappingChild(t, tolerance, "default")

	var schemaDefault float64
	if err := yamlcodec.UnmarshalNode(defaultNode, &schemaDefault); err != nil {
		t.Fatalf("failed to decode aggregation tolerance default: %v", err)
	}

	config := AggregationConfig{}
	config.ApplyDefaults()
	if config.Tolerance != schemaDefault {
		t.Fatalf("runtime aggregation tolerance default = %v, schema default = %v", config.Tolerance, schemaDefault)
	}
}

func readExtractSchema(t *testing.T) yaml.Node {
	t.Helper()

	path := filepath.Join("..", "..", "..", "schemas", "extract", "v0.1.0", "extract-record-match-schema.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read extract schema: %v", err)
	}

	doc, err := yamlcodec.LoadBytes(data)
	if err != nil {
		t.Fatalf("failed to parse extract schema: %v", err)
	}
	return doc.IntoRoot()
}

func assertBoolDefaultMatches(t *testing.T, properties yaml.Node, field string, runtimeDefault bool) {
	t.Helper()

	fieldNode := mustMappingChild(t, properties, field)
	defaultNode := mustDirectMappingChild(t, fieldNode, "default")
	schemaDefault, ok := defaultNode.Value().AsBool()
	if !ok {
		t.Fatalf("%s default node kind = %s, want bool", field, defaultNode.Value().KindName())
	}
	if runtimeDefault != schemaDefault {
		t.Fatalf("%s runtime default = %v, schema default = %v", field, runtimeDefault, schemaDefault)
	}
}

func mustMappingChild(t *testing.T, node yaml.Node, path ...string) yaml.Node {
	t.Helper()

	current := node
	for _, key := range path {
		current = mustDirectMappingChild(t, current, key)
	}
	return current
}

func mustDirectMappingChild(t *testing.T, node yaml.Node, key string) yaml.Node {
	t.Helper()

	m, ok := node.Value().AsMapping()
	if !ok {
		t.Fatalf("node for key %q kind = %s, want mapping", key, node.Value().KindName())
	}
	child, found := m.Get(key)
	if !found {
		t.Fatalf("key %q not found", key)
	}
	return *child
}

func TestUnmarshalValidationMetadataRejectsUnknownFieldsAndYAML11Booleans(t *testing.T) {
	for name, bad := range map[string]string{
		"unknown_failure_policy_field": "enable: true\nfailure_policy:\n  fail_on_error: true\n",
		"yaml11_boolean_word":          "enable: yes\n",
	} {
		var meta ValidationMetadata
		if err := UnmarshalValidationMetadataYAML([]byte(bad), &meta); err == nil {
			t.Fatalf("%s: expected error, got nil (%+v)", name, meta)
		}
	}
}

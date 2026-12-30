package validation

import (
	"errors"
	"fmt"
	"strings"

	"github.com/fulmenhq/goneat/pkg/schema"
)

// SupportedSchemaDrafts lists the JSON Schema drafts embedded for offline
// compilation and validation.
const SupportedSchemaDrafts = "draft-04, draft-06, draft-07, 2019-09, 2020-12"

const (
	admissionReasonDialect       = "unsupported-dialect"
	admissionReasonUnknownFormat = "unknown-format"
	admissionReasonResource      = "resource"
	admissionReasonUnresolvedRef = "unresolved-reference"
	admissionReasonInvalidSchema = "invalid-schema"
)

// CompileSchemaValidator compiles JSON or YAML schema bytes into a reusable
// offline validator and formats admission refusals with offline guidance.
func CompileSchemaValidator(schemaBytes []byte) (*schema.Validator, error) {
	validator, err := schema.NewValidatorFromBytes(schemaBytes)
	if err != nil {
		return nil, WrapSchemaCompileError(err)
	}
	return validator, nil
}

// ValidateWithSchemaBytes validates decoded data against JSON or YAML schema
// bytes offline and formats schema admission refusals with offline guidance.
func ValidateWithSchemaBytes(schemaBytes []byte, data interface{}) (*schema.Result, error) {
	result, err := schema.ValidateFromBytes(schemaBytes, data)
	if err != nil {
		return nil, WrapSchemaCompileError(err)
	}
	return result, nil
}

// ValidateDataWithSchemaBytes decodes JSON or YAML instance bytes, validates
// them against JSON or YAML schema bytes offline, and formats schema admission
// refusals with offline guidance.
func ValidateDataWithSchemaBytes(schemaBytes, dataBytes []byte) (*schema.Result, error) {
	result, err := schema.ValidateDataFromBytes(schemaBytes, dataBytes)
	if err != nil {
		return nil, WrapSchemaCompileError(err)
	}
	return result, nil
}

// WrapSchemaCompileError wraps a goneat *schema.AdmissionError with clear,
// user-facing offline refusal context while preserving %w error unwrapping.
func WrapSchemaCompileError(err error) error {
	if err == nil {
		return nil
	}
	var ae *schema.AdmissionError
	if !errors.As(err, &ae) {
		return err
	}

	switch ae.Reason {
	case admissionReasonDialect:
		return fmt.Errorf(
			"offline schema compilation refused unsupported JSON Schema dialect (supported built-in drafts: %s; external meta-schemas are not fetched): %w",
			SupportedSchemaDrafts,
			err,
		)
	case admissionReasonUnresolvedRef:
		if strings.Contains(ae.Detail, "opaque base") {
			return fmt.Errorf(
				"offline schema compilation refused unresolved relative schema reference: %w",
				err,
			)
		}
		return fmt.Errorf(
			"offline schema compilation refused a $schema or $ref that is not built in (supported built-in drafts: %s; schema resolution is offline — nothing is fetched; put shared definitions under $defs or definitions): %w",
			SupportedSchemaDrafts,
			err,
		)
	case admissionReasonUnknownFormat:
		return fmt.Errorf(
			"offline schema compilation refused unsupported format keyword (format assertions are enforced across all JSON Schema drafts): %w",
			err,
		)
	case admissionReasonResource:
		return fmt.Errorf(
			"offline schema compilation refused schema resource identifier: %w",
			err,
		)
	case admissionReasonInvalidSchema:
		return fmt.Errorf(
			"offline schema compilation refused invalid JSON Schema definition: %w",
			err,
		)
	default:
		return fmt.Errorf(
			"offline schema compilation refused schema (%s): %w",
			ae.Reason,
			err,
		)
	}
}

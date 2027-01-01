package transforms

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// TrimTransform removes leading and trailing whitespace
func TrimTransform(value string, params map[string]interface{}) (string, error) {
	return strings.TrimSpace(value), nil
}

// LTrimTransform removes leading whitespace
func LTrimTransform(value string, params map[string]interface{}) (string, error) {
	return strings.TrimLeft(value, " \t\n\r"), nil
}

// RTrimTransform removes trailing whitespace
func RTrimTransform(value string, params map[string]interface{}) (string, error) {
	return strings.TrimRight(value, " \t\n\r"), nil
}

// UpperTransform converts to uppercase
func UpperTransform(value string, params map[string]interface{}) (string, error) {
	return strings.ToUpper(value), nil
}

// LowerTransform converts to lowercase
func LowerTransform(value string, params map[string]interface{}) (string, error) {
	return strings.ToLower(value), nil
}

// TitleTransform converts to title case
func TitleTransform(value string, params map[string]interface{}) (string, error) {
	caser := cases.Title(language.English)
	return caser.String(value), nil
}

// ReplaceTransform replaces substrings
func ReplaceTransform(value string, params map[string]interface{}) (string, error) {
	old, ok := params["old"].(string)
	if !ok {
		return "", fmt.Errorf("replace transform requires 'old' parameter")
	}
	new, ok := params["new"].(string)
	if !ok {
		return "", fmt.Errorf("replace transform requires 'new' parameter")
	}
	return strings.ReplaceAll(value, old, new), nil
}

// BlindStringTransform blinds sensitive string data with configurable masking
func BlindStringTransform(value string, params map[string]interface{}) (string, error) {
	mode := "keep_first"
	count := 4
	maskChar := "*"

	if m, ok := params["mode"].(string); ok {
		mode = m
	}
	if rawCount, exists := params["count"]; exists && rawCount != nil {
		parsedCount, err := parseBlindCount(rawCount)
		if err != nil {
			return "", err
		}
		count = parsedCount
	}
	if mc, ok := params["mask_char"].(string); ok && len(mc) > 0 {
		maskChars := []rune(mc)
		maskChar = string(maskChars[0])
	}

	runes := []rune(value)
	if len(runes) == 0 {
		return value, nil
	}

	switch mode {
	case "keep_first":
		if count >= len(runes) {
			return strings.Repeat(maskChar, len(runes)), nil
		}
		return string(runes[:count]) + strings.Repeat(maskChar, len(runes)-count), nil
	case "keep_last":
		if count >= len(runes) {
			return strings.Repeat(maskChar, len(runes)), nil
		}
		return strings.Repeat(maskChar, len(runes)-count) + string(runes[len(runes)-count:]), nil
	case "keep_domain":
		// For email-like strings, keep domain
		atRuneIdx := -1
		for idx := len(runes) - 1; idx >= 0; idx-- {
			if runes[idx] == '@' {
				atRuneIdx = idx
				break
			}
		}
		if atRuneIdx > 0 {
			local := runes[:atRuneIdx]
			domain := string(runes[atRuneIdx:])
			if len(local) <= count {
				return strings.Repeat(maskChar, len(local)) + domain, nil
			}
			return string(local[:count]) + strings.Repeat(maskChar, len(local)-count) + domain, nil
		}
		// Fall back to keep_first masking when no domain separator is present
		if count >= len(runes) {
			return strings.Repeat(maskChar, len(runes)), nil
		}
		return string(runes[:count]) + strings.Repeat(maskChar, len(runes)-count), nil
	case "mask_all":
		return strings.Repeat(maskChar, len(runes)), nil
	default:
		return "", fmt.Errorf("unknown blind_string mode: %s", mode)
	}
}

func parseBlindCount(raw interface{}) (int, error) {
	switch c := raw.(type) {
	case int:
		if c < 0 {
			return 0, fmt.Errorf("blind_string count must be non-negative, got %d", c)
		}
		return c, nil
	case int64:
		if c < 0 || c > int64(math.MaxInt) {
			return 0, fmt.Errorf("blind_string count out of range: %d", c)
		}
		return int(c), nil
	case uint64:
		if c > uint64(math.MaxInt) {
			return 0, fmt.Errorf("blind_string count out of range: %d", c)
		}
		return int(c), nil
	case float64:
		maxExclusive := math.Ldexp(1, strconv.IntSize-1)
		if math.IsNaN(c) || math.IsInf(c, 0) || math.Trunc(c) != c || c < 0 || c >= maxExclusive {
			return 0, fmt.Errorf("blind_string count must be a non-negative integer, got %v", c)
		}
		return int(c), nil
	case *big.Int:
		if c == nil || c.Sign() < 0 || !c.IsInt64() || c.Int64() > int64(math.MaxInt) {
			return 0, fmt.Errorf("blind_string count out of range: %v", c)
		}
		return int(c.Int64()), nil
	default:
		return 0, fmt.Errorf("blind_string count must be a non-negative integer, got %T", raw)
	}
}

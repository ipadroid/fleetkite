package extension

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

func inJSONDomain(value any) (any, error) {
	_, normalized, err := encodeJSONDomain(value)
	return normalized, err
}

func encodeJSONDomain(value any) (json.RawMessage, any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > maxJSValue {
		return nil, nil, fmt.Errorf("plugin argument data exceeds %d bytes", maxJSValue)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var normalized any
	if err := decoder.Decode(&normalized); err != nil {
		return nil, nil, err
	}
	if err := verifyNumbers(normalized, 0); err != nil {
		return nil, nil, err
	}
	return raw, normalized, nil
}

func verifyNumbers(value any, depth int) error {
	if depth > 64 {
		return fmt.Errorf("plugin arguments exceed maximum nesting")
	}
	switch v := value.(type) {
	case json.Number:
		f, err := strconv.ParseFloat(v.String(), 64)
		if err != nil || (math.Trunc(f) == f && math.Abs(f) > (1<<53)-1) {
			return fmt.Errorf("number exceeds JavaScript safe range")
		}
	case map[string]any:
		for key, item := range v {
			if err := verifyNumbers(item, depth+1); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
	case []any:
		for i, item := range v {
			if err := verifyNumbers(item, depth+1); err != nil {
				return fmt.Errorf("[%d]: %w", i, err)
			}
		}
	}
	return nil
}

// Package auditplan defines the structured audit verdict protocol.
package auditplan

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	verdictProtocolVersion = 1
	maxSummaryRunes        = 256
	maxEvidenceRunes       = 1024
	maxRecommendationRunes = 1024
	maxVerdictEncodedBytes = 16 * 1024
)

// Verdict is a validated, redacted plugin audit judgement. Identity, status,
// scoring and remediation data belong to the host and are not part of it.
type Verdict struct {
	Version        int    `json:"version"`
	Severity       string `json:"severity"`
	Summary        string `json:"summary"`
	Evidence       string `json:"evidence"`
	Recommendation string `json:"recommendation"`
}

var (
	errRedactorRequired      = errors.New("audit verdict: redactor is required")
	errInvalidObject         = errors.New("audit verdict: expected map[string]any")
	errUnexpectedField       = errors.New("audit verdict: unexpected field")
	errInvalidVersion        = errors.New("audit verdict: version must be integer 1")
	errInvalidSeverity       = errors.New("audit verdict: invalid severity")
	errInvalidSummary        = errors.New("audit verdict: invalid summary")
	errInvalidEvidence       = errors.New("audit verdict: invalid evidence")
	errInvalidRecommendation = errors.New("audit verdict: invalid recommendation")
	errVerdictTooLarge       = errors.New("audit verdict: encoded item exceeds 16 KiB")
)

// ParseVerdict validates and redacts a plugin's data.audit value according to
// protocol version 1. Only a canonical map[string]any with the five protocol
// fields is accepted. Errors never include input values or custom keys, and a
// failed call always returns the zero Verdict.
func ParseVerdict(value any, redact func(string) string) (Verdict, error) {
	if redact == nil {
		return Verdict{}, errRedactorRequired
	}

	fields, ok := value.(map[string]any)
	if !ok || fields == nil {
		return Verdict{}, errInvalidObject
	}

	for key := range fields {
		switch key {
		case "version", "severity", "summary", "evidence", "recommendation":
		default:
			return Verdict{}, errUnexpectedField
		}
	}

	rawVersion, ok := fields["version"]
	if !ok || !isProtocolVersion(rawVersion) {
		return Verdict{}, errInvalidVersion
	}

	rawSeverity, ok := fields["severity"]
	if !ok {
		return Verdict{}, errInvalidSeverity
	}
	severity, ok := rawSeverity.(string)
	if !ok || !isValidSeverity(severity) {
		return Verdict{}, errInvalidSeverity
	}

	rawSummary, ok := fields["summary"]
	if !ok {
		return Verdict{}, errInvalidSummary
	}
	summary, ok := rawSummary.(string)
	if !ok || !validTextField(summary, maxSummaryRunes, true) {
		return Verdict{}, errInvalidSummary
	}

	evidence := ""
	evidencePresent := false
	if rawEvidence, ok := fields["evidence"]; ok {
		evidencePresent = true
		evidence, ok = rawEvidence.(string)
		if !ok || !validTextField(evidence, maxEvidenceRunes, false) {
			return Verdict{}, errInvalidEvidence
		}
	}

	recommendation := ""
	recommendationPresent := false
	if rawRecommendation, ok := fields["recommendation"]; ok {
		recommendationPresent = true
		recommendation, ok = rawRecommendation.(string)
		if !ok || !validTextField(recommendation, maxRecommendationRunes, false) {
			return Verdict{}, errInvalidRecommendation
		}
	}

	summary = redact(summary)
	if evidencePresent {
		evidence = redact(evidence)
	}
	if recommendationPresent {
		recommendation = redact(recommendation)
	}

	if !validTextField(summary, maxSummaryRunes, true) {
		return Verdict{}, errInvalidSummary
	}
	if evidencePresent && !validTextField(evidence, maxEvidenceRunes, false) {
		return Verdict{}, errInvalidEvidence
	}
	if recommendationPresent && !validTextField(recommendation, maxRecommendationRunes, false) {
		return Verdict{}, errInvalidRecommendation
	}

	verdict := Verdict{
		Version:        verdictProtocolVersion,
		Severity:       severity,
		Summary:        summary,
		Evidence:       evidence,
		Recommendation: recommendation,
	}
	if !verdictWithinEncodedLimit(verdict) {
		return Verdict{}, errVerdictTooLarge
	}
	return verdict, nil
}

func isProtocolVersion(raw any) bool {
	switch v := raw.(type) {
	case int:
		return v == verdictProtocolVersion
	case float64:
		return v == verdictProtocolVersion
	case json.Number:
		return string(v) == "1"
	default:
		return false
	}
}

func isValidSeverity(severity string) bool {
	switch severity {
	case "high", "medium", "low", "info", "pass":
		return true
	default:
		return false
	}
}

func validTextField(text string, maxRunes int, requireNonBlank bool) bool {
	if len(text) > maxRunes*utf8.UTFMax {
		return false
	}
	if !utf8.ValidString(text) {
		return false
	}
	if utf8.RuneCountInString(text) > maxRunes {
		return false
	}
	for _, r := range text {
		if unicode.IsControl(r) {
			return false
		}
	}
	if requireNonBlank && strings.TrimSpace(text) == "" {
		return false
	}
	return true
}

func verdictWithinEncodedLimit(verdict Verdict) bool {
	encoded, err := json.Marshal(verdict)
	return err == nil && len(encoded) <= maxVerdictEncodedBytes
}

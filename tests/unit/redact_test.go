package unit_test

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"solvio-agent/internal/coreapi"
)

func TestRedactStringPatternsAndPreservation(t *testing.T) {
	t.Parallel()

	const (
		secretLong  = "super-secret-value-123456"
		secretShort = "super-secret"
		jwtSample   = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"
		googleKey   = "AIzaSyD-1234567890abcdefghijk"
		skKey       = "sk-proj1234567890abcdefghijk"
		uuidVal     = "550e8400-e29b-41d4-a716-446655440000"
		tsUTC       = "2026-12-25T12:34:56.789Z"
		tsOffset    = "2026-12-25T19:34:56+07:00"
	)

	r := coreapi.NewRedactor(secretShort, secretLong, "abc", "sec+ret/val=1")

	// Known secrets (longest-first so secretLong is fully scrubbed, URL-encoded scrubbed, <4 chars ignored).
	assert.Equal(t, "val=[REDACTED]", r.RedactString("val="+secretLong))
	assert.Equal(t, "q=[REDACTED]", r.RedactString("q=sec%2Bret%2Fval%3D1"))
	assert.Equal(t, "ordinary abc word", r.RedactString("ordinary abc word"))

	// Bearer, JWT, API keys.
	assert.Equal(t, "Bearer [REDACTED]", r.RedactString("Bearer "+jwtSample))
	assert.Equal(t, "jwt=[REDACTED_JWT]", r.RedactString("jwt="+jwtSample))
	assert.Equal(t, "[REDACTED_JWT]", r.RedactString(jwtSample))
	assert.Equal(t, "key [REDACTED_API_KEY]", r.RedactString("key "+googleKey))
	assert.Equal(t, "key [REDACTED_API_KEY]", r.RedactString("key "+skKey))

	// Header-like assignments.
	for _, tc := range []struct {
		in     string
		secret string
	}{
		{"X-Agent-Service-Key: my-header-secret", "my-header-secret"},
		{"X-Core-Service-Key: other-secret-value", "other-secret-value"},
		{"Authorization: Bearer " + jwtSample, jwtSample},
		{"Cookie: session=xyz123456", "xyz123456"},
		{"Set-Cookie: sid=topsecret99; HttpOnly", "topsecret99"},
		{`api_key=abcdef123456`, "abcdef123456"},
		{`"password": "myStrongPassword!"`, "myStrongPassword!"},
		{`secret=hidden999`, "hidden999"},
		{`token="quotedToken123"`, "quotedToken123"},
	} {
		out := r.RedactString(tc.in)
		assert.NotContains(t, out, tc.secret, "input: %s", tc.in)
		assert.Contains(t, out, "[REDACTED]", "input: %s", tc.in)
	}

	// Emails and phones redacted.
	assert.Equal(t, "contact [REDACTED_EMAIL]", r.RedactString("contact alice.smith+test@example.com"))
	for _, phone := range []string{"+62 812-3456-7890", "+1 (415) 555-2671", "081234567890", "0812-3456-7890"} {
		assert.Equal(t, "call [REDACTED_PHONE]", r.RedactString("call "+phone), "phone: %s", phone)
	}

	// UUIDs, ISO timestamps, dates, order/case numbers, small ints preserved.
	preserved := fmt.Sprintf("case SV-2026-0001 order ORD-2026-0001 id %s at %s and %s date 2026-12-25 size 123456", uuidVal, tsUTC, tsOffset)
	assert.Equal(t, preserved, r.RedactString(preserved))

	// Control characters and CRLF scrubbed.
	ctrlOut := r.RedactString("line1\r\nline2\t\x00\x1f\x7fend")
	assert.NotContains(t, ctrlOut, "\r")
	assert.NotContains(t, ctrlOut, "\n")
	assert.NotContains(t, ctrlOut, "\x00")
	assert.NotContains(t, ctrlOut, "\x7f")
	assert.Equal(t, "line1  line2    end", ctrlOut)

	// Package-level helper & summary cap.
	longSummary := strings.Repeat("a", 650) + "\r\n" + googleKey
	sanitized := coreapi.SanitizeLogSummary(longSummary)
	assert.Equal(t, 500, utf8.RuneCountInString(sanitized))
	assert.NotContains(t, sanitized, "\n")
	assert.NotContains(t, sanitized, googleKey)
}

func TestRedactDetailsImmutabilityBoundsAndCycles(t *testing.T) {
	t.Parallel()

	r := coreapi.NewRedactor("configured-secret-xyz")

	assert.Nil(t, r.RedactDetails(nil))
	empty := map[string]any{}
	clonedEmpty := r.RedactDetails(empty)
	require.NotNil(t, clonedEmpty)
	assert.Empty(t, clonedEmpty)

	// Sensitive keys wholesale scrubbing + deep clone immutability.
	orig := map[string]any{
		"runId":         "550e8400-e29b-41d4-a716-446655440000",
		"apiKey":        "plain-value",
		"customerEmail": "bob@example.com",
		"phoneNumber":   "+62 812-3456-7890",
		"shippingAddress": map[string]any{
			"street": "Jl. Sudirman 1",
		},
		"note": "leaked configured-secret-xyz here",
		"nested": map[string]any{
			"safe":  "ok",
			"token": "should-hide",
		},
		"items": []any{"one", "bob@example.com"},
	}

	got := r.RedactDetails(orig)
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440000", got["runId"])
	assert.Equal(t, "[REDACTED]", got["apiKey"])
	assert.Equal(t, "[REDACTED]", got["customerEmail"])
	assert.Equal(t, "[REDACTED]", got["phoneNumber"])
	assert.Equal(t, "[REDACTED]", got["shippingAddress"])
	assert.Equal(t, "leaked [REDACTED] here", got["note"])
	nestedGot := got["nested"].(map[string]any)
	assert.Equal(t, "ok", nestedGot["safe"])
	assert.Equal(t, "[REDACTED]", nestedGot["token"])
	itemsGot := got["items"].([]any)
	assert.Equal(t, "[REDACTED_EMAIL]", itemsGot[1])

	// Verify caller input was never mutated.
	nestedGot["safe"] = "mutated"
	itemsGot[0] = "mutated"
	assert.Equal(t, "ok", orig["nested"].(map[string]any)["safe"])
	assert.Equal(t, "one", orig["items"].([]any)[0])
	assert.Equal(t, "bob@example.com", orig["customerEmail"])

	// Depth bound.
	deep := map[string]any{"leaf": "bottom"}
	for i := 0; i < 12; i++ {
		deep = map[string]any{"child": deep}
	}
	redactedDeep := r.RedactDetails(deep)
	assert.Contains(t, fmt.Sprint(redactedDeep), "[MAX_DEPTH]")

	// Map entry count bound.
	wide := map[string]any{}
	for i := 0; i < 125; i++ {
		wide[fmt.Sprintf("k%03d", i)] = i
	}
	redactedWide := r.RedactDetails(wide)
	assert.Equal(t, 25, redactedWide["_truncatedEntries"])
	assert.Len(t, redactedWide, 101)

	// Slice length bound.
	longSlice := make([]any, 130)
	for i := range longSlice {
		longSlice[i] = i
	}
	redactedSlice := r.RedactDetails(map[string]any{"arr": longSlice})
	assert.Len(t, redactedSlice["arr"].([]any), 100)

	// String length bound.
	longStr := strings.Repeat("x", 3000)
	redactedStr := r.RedactDetails(map[string]any{"big": longStr})["big"].(string)
	assert.Equal(t, 2048+3, utf8.RuneCountInString(redactedStr))

	// Cyclic map safety.
	cycMap := map[string]any{"name": "cycle"}
	cycMap["self"] = cycMap
	redactedCycMap := r.RedactDetails(cycMap)
	assert.Equal(t, "[CIRCULAR]", redactedCycMap["self"].(map[string]any)["_truncated"])

	// Cyclic slice safety.
	cycSlice := make([]any, 1)
	cycSlice[0] = cycSlice
	redactedCycSlice := r.RedactDetails(map[string]any{"loop": cycSlice})
	inner := redactedCycSlice["loop"].([]any)[0].([]any)
	assert.Equal(t, "[CIRCULAR]", inner[0])
}

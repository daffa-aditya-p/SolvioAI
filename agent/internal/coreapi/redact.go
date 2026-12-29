package coreapi

import (
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	redactToken      = "[REDACTED]"
	redactJWTToken   = "[REDACTED_JWT]"
	redactKeyToken   = "[REDACTED_API_KEY]"
	redactEmailToken = "[REDACTED_EMAIL]"
	redactPhoneToken = "[REDACTED_PHONE]"
	redactCircular   = "[CIRCULAR]"
	redactTruncated  = "[MAX_DEPTH]"

	maxRedactDepth    = 8
	maxRedactEntries  = 100
	maxRedactSliceLen = 100
	maxRedactStrRunes = 2048
	maxSummaryRunes   = 500
	minSecretLen      = 4
)

var (
	headerAssignRe = regexp.MustCompile(`(?i)((?:x-agent-service-key|x-core-service-key|authorization|cookie|set-cookie|api[_-]?key|password|secret|token)["']?\s*[:=]\s*)(?:(?:bearer|basic|token)\s+)?(?:"[^"]*"|'[^']*'|[^\s,;&"']+)`)
	bearerRe       = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`)
	jwtRe          = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b`)
	googleKeyRe     = regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{10,}\b`)
	geminiAuthKeyRe = regexp.MustCompile(`\bAQ\.[0-9A-Za-z._-]{10,}\b`)
	groqKeyRe       = regexp.MustCompile(`\bgsk_[0-9A-Za-z_-]{10,}\b`)
	nvidiaKeyRe     = regexp.MustCompile(`\bnvapi-[0-9A-Za-z_-]{10,}\b`)
	skKeyRe         = regexp.MustCompile(`\bsk-[0-9A-Za-z_-]{10,}\b`)
	emailRe        = regexp.MustCompile(`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`)
	uuidSpanRe     = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	isoSpanRe      = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}(?:[T ]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})?)?\b`)
	phoneCandRe    = regexp.MustCompile(`(?:\+|00)?\d[\d().\s\-]{7,18}\d`)

	sensitiveKeySubstrings = []string{
		"secret",
		"token",
		"password",
		"apikey",
		"api_key",
		"authorization",
		"cookie",
		"servicekey",
		"service_key",
		"email",
		"phone",
		"address",
		"thought",
		"chainofthought",
		"chain_of_thought",
		"rawprompt",
		"raw_prompt",
		"systeminstruction",
		"system_instruction",
		"storagekey",
		"storage_key",
		"signedurl",
		"signed_url",
		"downloadurl",
		"download_url",
	}

	defaultRedactor = NewRedactor()
)

// Redactor scrubs configured secrets, credentials, PII, and control characters
// from strings, summaries, and nested event detail maps.
type Redactor struct {
	secrets []string
}

// NewRedactor creates a Redactor that scrubs exact occurrences of the provided
// secrets (and their URL-escaped forms) in addition to standard secret/PII
// patterns. Empty values and strings shorter than 4 bytes are ignored to avoid
// corrupting ordinary words.
func NewRedactor(secrets ...string) *Redactor {
	seen := make(map[string]struct{}, len(secrets)*2)
	list := make([]string, 0, len(secrets))
	add := func(s string) {
		if len(s) < minSecretLen {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		list = append(list, s)
	}
	for _, raw := range secrets {
		trimmed := strings.TrimSpace(raw)
		if len(trimmed) < minSecretLen {
			continue
		}
		add(trimmed)
		if esc := url.QueryEscape(trimmed); esc != trimmed {
			add(esc)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if len(list[i]) != len(list[j]) {
			return len(list[i]) > len(list[j])
		}
		return list[i] < list[j]
	})
	return &Redactor{secrets: list}
}

// RedactString scrubs secrets, API keys, Bearer tokens, JWTs, header-like
// assignments, emails, phone numbers (preserving UUIDs and ISO-8601 dates),
// and control characters.
func (r *Redactor) RedactString(s string) string {
	if s == "" {
		return ""
	}
	out := s
	if r != nil {
		for _, sec := range r.secrets {
			if strings.Contains(out, sec) {
				out = strings.ReplaceAll(out, sec, redactToken)
			}
		}
	}

	out = headerAssignRe.ReplaceAllString(out, "${1}"+redactToken)
	out = bearerRe.ReplaceAllString(out, "Bearer "+redactToken)
	out = jwtRe.ReplaceAllString(out, redactJWTToken)
	out = googleKeyRe.ReplaceAllString(out, redactKeyToken)
	out = geminiAuthKeyRe.ReplaceAllString(out, redactKeyToken)
	out = groqKeyRe.ReplaceAllString(out, redactKeyToken)
	out = nvidiaKeyRe.ReplaceAllString(out, redactKeyToken)
	out = skKeyRe.ReplaceAllString(out, redactKeyToken)
	out = emailRe.ReplaceAllString(out, redactEmailToken)
	out = redactPhonesPreservingTokens(out)
	out = replaceControlChars(out)
	return out
}

// SanitizeLogSummary redacts, trims, and bounds a single-line summary to 500 runes.
func (r *Redactor) SanitizeLogSummary(s string) string {
	redacted := strings.TrimSpace(r.RedactString(s))
	if utf8.RuneCountInString(redacted) <= maxSummaryRunes {
		return redacted
	}
	runes := []rune(redacted)
	return string(runes[:maxSummaryRunes])
}

// RedactDetails returns a sanitized deep clone of details without mutating the
// input. Recursion depth, map entry count, slice length, string length, and
// cycles are all bounded.
func (r *Redactor) RedactDetails(details map[string]any) map[string]any {
	if details == nil {
		return nil
	}
	active := make(map[uintptr]struct{})
	cloned := r.redactMap(details, 0, active)
	return cloned
}

// RedactString scrubs using the default secret-free Redactor.
func RedactString(s string) string {
	return defaultRedactor.RedactString(s)
}

// RedactDetails clones and scrubs details using the default secret-free Redactor.
func RedactDetails(details map[string]any) map[string]any {
	return defaultRedactor.RedactDetails(details)
}

// SanitizeLogSummary sanitizes a single-line summary using the default Redactor.
func SanitizeLogSummary(s string) string {
	return defaultRedactor.SanitizeLogSummary(s)
}

func (r *Redactor) redactMap(m map[string]any, depth int, active map[uintptr]struct{}) map[string]any {
	if depth >= maxRedactDepth {
		return map[string]any{"_truncated": redactTruncated}
	}
	ptr := reflect.ValueOf(m).Pointer()
	if ptr != 0 {
		if _, seen := active[ptr]; seen {
			return map[string]any{"_truncated": redactCircular}
		}
		active[ptr] = struct{}{}
		defer delete(active, ptr)
	}

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make(map[string]any, min(len(keys), maxRedactEntries))
	for i, k := range keys {
		if i >= maxRedactEntries {
			out["_truncatedEntries"] = len(keys) - maxRedactEntries
			break
		}
		safeKey := r.RedactString(k)
		if isSensitiveKey(k) {
			out[safeKey] = redactToken
			continue
		}
		out[safeKey] = r.redactValue(m[k], depth+1, active)
	}
	return out
}

func (r *Redactor) redactValue(v any, depth int, active map[uintptr]struct{}) any {
	if v == nil {
		return nil
	}
	if depth > maxRedactDepth {
		return redactTruncated
	}

	switch val := v.(type) {
	case string:
		return r.redactBoundedString(val)
	case json.RawMessage:
		return r.redactBoundedString(string(val))
	case []byte:
		return r.redactBoundedString(string(val))
	case bool, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64, json.Number:
		return val
	case map[string]any:
		if val == nil {
			return nil
		}
		return r.redactMap(val, depth, active)
	case []any:
		if val == nil {
			return nil
		}
		return r.redactAnySlice(val, depth, active)
	case []string:
		if val == nil {
			return nil
		}
		limit := min(len(val), maxRedactSliceLen)
		out := make([]any, 0, limit)
		for i := 0; i < limit; i++ {
			out = append(out, r.redactBoundedString(val[i]))
		}
		return out
	case fmt.Stringer:
		// Guard against nil typed pointers implementing Stringer.
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Pointer && rv.IsNil() {
			return nil
		}
		return r.redactBoundedString(val.String())
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		ptr := rv.Pointer()
		if _, seen := active[ptr]; seen {
			return redactCircular
		}
		active[ptr] = struct{}{}
		defer delete(active, ptr)
		return r.redactValue(rv.Elem().Interface(), depth+1, active)

	case reflect.Map:
		if rv.IsNil() {
			return nil
		}
		ptr := rv.Pointer()
		if ptr != 0 {
			if _, seen := active[ptr]; seen {
				return redactCircular
			}
			active[ptr] = struct{}{}
			defer delete(active, ptr)
		}
		if depth >= maxRedactDepth {
			return redactTruncated
		}
		conv := make(map[string]any, min(rv.Len(), maxRedactEntries))
		iter := rv.MapRange()
		for iter.Next() {
			k := fmt.Sprint(iter.Key().Interface())
			conv[k] = iter.Value().Interface()
		}
		return r.redactMap(conv, depth, active)

	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return nil
		}
		if rv.Kind() == reflect.Slice && rv.Len() > 0 {
			ptr := rv.Pointer()
			if _, seen := active[ptr]; seen {
				return redactCircular
			}
			active[ptr] = struct{}{}
			defer delete(active, ptr)
		}
		if depth >= maxRedactDepth {
			return redactTruncated
		}
		limit := min(rv.Len(), maxRedactSliceLen)
		out := make([]any, 0, limit)
		for i := 0; i < limit; i++ {
			out = append(out, r.redactValue(rv.Index(i).Interface(), depth+1, active))
		}
		return out

	default:
		return r.redactBoundedString(fmt.Sprint(v))
	}
}

func (r *Redactor) redactAnySlice(s []any, depth int, active map[uintptr]struct{}) []any {
	if depth >= maxRedactDepth {
		return []any{redactTruncated}
	}
	if len(s) > 0 {
		ptr := reflect.ValueOf(s).Pointer()
		if _, seen := active[ptr]; seen {
			return []any{redactCircular}
		}
		active[ptr] = struct{}{}
		defer delete(active, ptr)
	}
	limit := min(len(s), maxRedactSliceLen)
	out := make([]any, 0, limit)
	for i := 0; i < limit; i++ {
		out = append(out, r.redactValue(s[i], depth+1, active))
	}
	return out
}

func (r *Redactor) redactBoundedString(s string) string {
	redacted := r.RedactString(s)
	if utf8.RuneCountInString(redacted) <= maxRedactStrRunes {
		return redacted
	}
	runes := []rune(redacted)
	return string(runes[:maxRedactStrRunes]) + "..."
}

func isSensitiveKey(k string) bool {
	lower := strings.ToLower(k)
	for _, sub := range sensitiveKeySubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

// redactPhonesPreservingTokens replaces phone-like spans (9..15 digits) while
// explicitly preserving UUIDs and ISO-8601 dates/timestamps.
func redactPhonesPreservingTokens(s string) string {
	protected := make([][2]int, 0)
	for _, loc := range uuidSpanRe.FindAllStringIndex(s, -1) {
		protected = append(protected, [2]int{loc[0], loc[1]})
	}
	for _, loc := range isoSpanRe.FindAllStringIndex(s, -1) {
		protected = append(protected, [2]int{loc[0], loc[1]})
	}

	locs := phoneCandRe.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return s
	}

	var b strings.Builder
	cursor := 0
	for _, loc := range locs {
		start, end := loc[0], loc[1]
		if start < cursor {
			continue
		}
		if overlapsAny(start, end, protected) {
			continue
		}
		if isWordOrHexAdjacent(s, start, end) {
			continue
		}
		digits := countDigits(s[start:end])
		if digits < 9 || digits > 15 {
			continue
		}
		b.WriteString(s[cursor:start])
		b.WriteString(redactPhoneToken)
		cursor = end
	}
	if cursor == 0 {
		return s
	}
	b.WriteString(s[cursor:])
	return b.String()
}

func overlapsAny(start, end int, spans [][2]int) bool {
	for _, sp := range spans {
		if start < sp[1] && end > sp[0] {
			return true
		}
	}
	return false
}

func isWordOrHexAdjacent(s string, start, end int) bool {
	if start > 0 {
		prev := s[start-1]
		if isAlnum(prev) || prev == '-' {
			return true
		}
	}
	if end < len(s) {
		next := s[end]
		if isAlnum(next) || next == '-' {
			return true
		}
	}
	return false
}

func isAlnum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func countDigits(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			n++
		}
	}
	return n
}

func replaceControlChars(s string) string {
	hasCtrl := false
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			hasCtrl = true
			break
		}
	}
	if !hasCtrl {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			b.WriteByte(' ')
		} else {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

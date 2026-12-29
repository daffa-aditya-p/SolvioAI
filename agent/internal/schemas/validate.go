package schemas

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
)

var defaultValidator = NewValidator()

// NewValidator returns a validator/v10 instance configured for Solvio schemas.
func NewValidator() *validator.Validate {
	v := validator.New(validator.WithRequiredStructEnabled())
	_ = v.RegisterValidation("canonical_uuid", func(fl validator.FieldLevel) bool {
		return IsCanonicalUUID(fl.Field().String())
	})
	return v
}

// IsCanonicalUUID reports whether s is an exact 36-character hyphenated UUID
// (8-4-4-4-12 hex layout). Forms accepted by uuid.Parse such as urn:uuid:...,
// {...}, 32-character hex strings, or whitespace-padded values are rejected.
func IsCanonicalUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	if s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return false
	}
	_, err := uuid.Parse(s)
	return err == nil
}

// CanonicalEvidenceIDs returns a new sorted, deduplicated slice of evidence IDs
// for deterministic retry payloads without mutating the caller's slice.
func CanonicalEvidenceIDs(ids []string) []string {
	if len(ids) == 0 {
		return []string{}
	}
	copied := make([]string, len(ids))
	copy(copied, ids)
	sort.Strings(copied)

	out := copied[:0]
	for _, id := range copied {
		if len(out) == 0 || out[len(out)-1] != id {
			out = append(out, id)
		}
	}
	res := make([]string, len(out))
	copy(res, out)
	return res
}

// ValidateResolutionProposal strictly validates a ResolutionProposal before it
// is sent to Core Backend. When maxAffectedQty > 0, SHIP_REPLACEMENT_COMPONENT
// action.quantity must not exceed maxAffectedQty (matching live Core Backend's
// 400 VALIDATION_ERROR check). This function never mutates p.EvidenceIDs.
func ValidateResolutionProposal(v *validator.Validate, p ResolutionProposal, maxAffectedQty int) error {
	if v == nil {
		v = defaultValidator
	}
	if err := v.Struct(p); err != nil {
		return fmt.Errorf("proposal validation failed: %w", err)
	}
	if !p.ProposalType.IsValid() {
		return fmt.Errorf("unsupported proposalType %q", p.ProposalType)
	}
	if utf8.RuneCountInString(strings.TrimSpace(p.Summary)) < 10 {
		return fmt.Errorf("summary must contain at least 10 non-whitespace characters")
	}
	if utf8.RuneCountInString(strings.TrimSpace(p.Rationale)) < 10 {
		return fmt.Errorf("rationale must contain at least 10 non-whitespace characters")
	}
	if p.CustomerMessageDraft != nil && utf8.RuneCountInString(*p.CustomerMessageDraft) > 2000 {
		return fmt.Errorf("customerMessageDraft must not exceed 2000 characters")
	}

	for i, id := range p.EvidenceIDs {
		if !IsCanonicalUUID(id) {
			return fmt.Errorf("evidenceIds[%d] must be a canonical 36-char UUID, got %q", i, id)
		}
	}

	for i, fact := range p.SupportingFacts {
		if strings.TrimSpace(fact.Key) == "" {
			return fmt.Errorf("supportingFacts[%d].key must not be blank", i)
		}
		if strings.TrimSpace(fact.Source) == "" {
			return fmt.Errorf("supportingFacts[%d].source must not be blank", i)
		}
		if err := validateSupportingFactValue(fact.Value); err != nil {
			return fmt.Errorf("supportingFacts[%d].value: %w", i, err)
		}
	}

	fields, err := decodeStrictJSONObject(p.Action)
	if err != nil {
		return fmt.Errorf("action: %w", err)
	}

	rawType, ok := fields["type"]
	if !ok {
		return fmt.Errorf("action.type is required")
	}
	actionTypeStr, err := decodeJSONString(rawType)
	if err != nil {
		return fmt.Errorf("action.type must be a string: %w", err)
	}
	actionType := ProposalType(actionTypeStr)
	if actionType != p.ProposalType {
		return fmt.Errorf("action.type (%q) does not match proposalType (%q)", actionTypeStr, p.ProposalType)
	}

	switch actionType {
	case ProposalTypeShipReplacementComponent:
		return validateReplacementAction(v, fields, maxAffectedQty)
	case ProposalTypeScheduleTechnician:
		return validateTechnicianAction(v, fields)
	default:
		return fmt.Errorf("unsupported action.type %q", actionTypeStr)
	}
}

func validateReplacementAction(v *validator.Validate, fields map[string]json.RawMessage, maxAffectedQty int) error {
	allowed := map[string]bool{
		"type":              true,
		"componentId":       true,
		"quantity":          true,
		"sourceWarehouseId": true,
	}
	if err := enforceExactKeys(fields, allowed); err != nil {
		return fmt.Errorf("action: %w", err)
	}

	componentID, err := decodeJSONString(fields["componentId"])
	if err != nil {
		return fmt.Errorf("action.componentId must be a string: %w", err)
	}
	if !IsCanonicalUUID(componentID) {
		return fmt.Errorf("action.componentId must be a canonical 36-char UUID, got %q", componentID)
	}

	warehouseID, err := decodeJSONString(fields["sourceWarehouseId"])
	if err != nil {
		return fmt.Errorf("action.sourceWarehouseId must be a string: %w", err)
	}
	if !IsCanonicalUUID(warehouseID) {
		return fmt.Errorf("action.sourceWarehouseId must be a canonical 36-char UUID, got %q", warehouseID)
	}

	qty, err := decodeStrictJSONInt(fields["quantity"])
	if err != nil {
		return fmt.Errorf("action.quantity must be an integer: %w", err)
	}
	if qty < 1 {
		return fmt.Errorf("action.quantity must be >= 1, got %d", qty)
	}
	if maxAffectedQty > 0 && qty > maxAffectedQty {
		return fmt.Errorf("action.quantity (%d) exceeds case affectedQuantity (%d)", qty, maxAffectedQty)
	}

	act := ReplacementAction{
		Type:              ProposalTypeShipReplacementComponent,
		ComponentID:       componentID,
		Quantity:          qty,
		SourceWarehouseID: warehouseID,
	}
	if err := v.Struct(act); err != nil {
		return fmt.Errorf("action validation failed: %w", err)
	}
	return nil
}

func validateTechnicianAction(v *validator.Validate, fields map[string]json.RawMessage) error {
	allowed := map[string]bool{
		"type":          true,
		"serviceSlotId": true,
	}
	if err := enforceExactKeys(fields, allowed); err != nil {
		return fmt.Errorf("action: %w", err)
	}

	slotID, err := decodeJSONString(fields["serviceSlotId"])
	if err != nil {
		return fmt.Errorf("action.serviceSlotId must be a string: %w", err)
	}
	if !IsCanonicalUUID(slotID) {
		return fmt.Errorf("action.serviceSlotId must be a canonical 36-char UUID, got %q", slotID)
	}

	act := TechnicianAction{
		Type:          ProposalTypeScheduleTechnician,
		ServiceSlotID: slotID,
	}
	if err := v.Struct(act); err != nil {
		return fmt.Errorf("action validation failed: %w", err)
	}
	return nil
}

func enforceExactKeys(fields map[string]json.RawMessage, allowed map[string]bool) error {
	for key := range fields {
		if !allowed[key] {
			return fmt.Errorf("unexpected field %q", key)
		}
	}
	missing := make([]string, 0)
	for key := range allowed {
		if _, ok := fields[key]; !ok {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("missing required field(s): %s", strings.Join(missing, ", "))
	}
	return nil
}

// validateSupportingFactValue accepts any single non-null JSON value and
// rejects empty bytes, malformed JSON, bare null, or trailing tokens.
func validateSupportingFactValue(raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return fmt.Errorf("must not be empty")
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("must not be null")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var sink any
	if err := dec.Decode(&sink); err != nil {
		return fmt.Errorf("invalid JSON value: %w", err)
	}
	if err := ensureEOF(dec); err != nil {
		return fmt.Errorf("unexpected trailing data: %w", err)
	}
	return nil
}

// decodeStrictJSONObject parses a single JSON object, rejecting trailing tokens
// and duplicate keys at the top level while preserving exact key casing.
func decodeStrictJSONObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("must not be empty")
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid JSON object: %w", err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, fmt.Errorf("must be a JSON object")
	}

	fields := make(map[string]json.RawMessage)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("invalid object key: %w", err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, fmt.Errorf("object key must be a string")
		}
		if _, exists := fields[key]; exists {
			return nil, fmt.Errorf("duplicate key %q", key)
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, fmt.Errorf("invalid value for key %q: %w", key, err)
		}
		fields[key] = bytes.TrimSpace(val)
	}

	endTok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("unterminated JSON object: %w", err)
	}
	if d, ok := endTok.(json.Delim); !ok || d != '}' {
		return nil, fmt.Errorf("expected closing brace")
	}
	if err := ensureEOF(dec); err != nil {
		return nil, fmt.Errorf("unexpected trailing data: %w", err)
	}
	return fields, nil
}

func decodeJSONString(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", fmt.Errorf("expected JSON string")
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", err
	}
	return s, nil
}

func decodeStrictJSONInt(raw json.RawMessage) (int, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return 0, fmt.Errorf("empty value")
	}
	// Accept only base-10 integer literals (reject floats like 1.5/1.0, exponents, strings, booleans, null).
	start := 0
	if trimmed[0] == '-' {
		if len(trimmed) == 1 {
			return 0, fmt.Errorf("invalid integer literal")
		}
		start = 1
	}
	for i := start; i < len(trimmed); i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return 0, fmt.Errorf("expected integer literal, got %s", string(trimmed))
		}
	}
	n, err := strconv.Atoi(string(trimmed))
	if err != nil {
		return 0, err
	}
	return n, nil
}

func ensureEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("multiple JSON values present")
		}
		return err
	}
	return nil
}

package unit_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"solvio-agent/internal/schemas"
)

const (
	testUUID1 = "11111111-1111-4111-8111-111111111111"
	testUUID2 = "22222222-2222-4222-8222-222222222222"
	testUUID3 = "33333333-3333-4333-8333-333333333333"
)

func TestEnumsAndErrorCodes(t *testing.T) {
	t.Parallel()

	assert.True(t, schemas.UserRoleCustomerService.IsValid())
	assert.True(t, schemas.UserRoleSupervisor.IsValid())
	assert.False(t, schemas.UserRole("ADMIN").IsValid())

	for _, v := range []schemas.CaseType{schemas.CaseTypeMissingComponent, schemas.CaseTypeDamagedComponent} {
		assert.True(t, v.IsValid())
	}
	assert.False(t, schemas.CaseType("WRONG").IsValid())

	caseStatuses := []schemas.CaseStatus{
		schemas.CaseStatusOpen,
		schemas.CaseStatusInvestigating,
		schemas.CaseStatusWaitingForEvidence,
		schemas.CaseStatusAwaitingApproval,
		schemas.CaseStatusNeedsManualReview,
		schemas.CaseStatusActionInProgress,
		schemas.CaseStatusResolved,
		schemas.CaseStatusClosed,
	}
	assert.Len(t, caseStatuses, 8)
	for _, s := range caseStatuses {
		assert.True(t, s.IsValid())
	}

	runStatuses := []schemas.AgentRunStatus{
		schemas.AgentRunStatusQueued,
		schemas.AgentRunStatusRunning,
		schemas.AgentRunStatusCompleted,
		schemas.AgentRunStatusNeedsInput,
		schemas.AgentRunStatusNeedsManualReview,
		schemas.AgentRunStatusFailed,
		schemas.AgentRunStatusCancelled,
	}
	assert.Len(t, runStatuses, 7)
	for _, s := range runStatuses {
		assert.True(t, s.IsValid())
	}

	assert.False(t, schemas.IsAgentAllowedRunStatus(schemas.AgentRunStatusQueued))
	assert.False(t, schemas.IsAgentAllowedRunStatus(schemas.AgentRunStatusCancelled))
	assert.False(t, schemas.IsAgentAllowedRunStatus(schemas.AgentRunStatus("BOGUS")))
	for _, s := range []schemas.AgentRunStatus{
		schemas.AgentRunStatusRunning,
		schemas.AgentRunStatusCompleted,
		schemas.AgentRunStatusNeedsInput,
		schemas.AgentRunStatusNeedsManualReview,
		schemas.AgentRunStatusFailed,
	} {
		assert.True(t, schemas.IsAgentAllowedRunStatus(s))
	}

	eventTypes := []schemas.AgentEventType{
		schemas.AgentEventRunStarted,
		schemas.AgentEventToolCallStarted,
		schemas.AgentEventToolCallSucceeded,
		schemas.AgentEventToolCallFailed,
		schemas.AgentEventFactIdentified,
		schemas.AgentEventReplanningStarted,
		schemas.AgentEventReplanningCompleted,
		schemas.AgentEventEvidenceRequested,
		schemas.AgentEventProposalCreated,
		schemas.AgentEventRunStatusChanged,
		schemas.AgentEventAgentNote,
	}
	assert.Len(t, eventTypes, 11)
	for _, et := range eventTypes {
		assert.True(t, et.IsValid())
	}
	assert.False(t, schemas.AgentEventType("RAW_ADK_EVENT").IsValid())

	allCodes := []schemas.ErrorCode{
		schemas.ErrCodeValidationError,
		schemas.ErrCodeUnauthenticated,
		schemas.ErrCodeTokenExpired,
		schemas.ErrCodeForbiddenRole,
		schemas.ErrCodeNotFound,
		schemas.ErrCodeConflict,
		schemas.ErrCodeCaseInvalidState,
		schemas.ErrCodeActiveRunExists,
		schemas.ErrCodeProposalStale,
		schemas.ErrCodeProposalAlreadyDecided,
		schemas.ErrCodeDuplicateApproval,
		schemas.ErrCodeInsufficientStock,
		schemas.ErrCodeSlotUnavailable,
		schemas.ErrCodeActionInvalidState,
		schemas.ErrCodeUploadTooLarge,
		schemas.ErrCodeUnsupportedMedia,
		schemas.ErrCodeRateLimited,
		schemas.ErrCodeAgentDispatchFailed,
		schemas.ErrCodeInternalError,
		schemas.ErrCodeInvalidServiceKey,
		schemas.ErrCodeCaseNotInvestigating,
		schemas.ErrCodeRunNotRunning,
		schemas.ErrCodeProposalAlreadyExists,
		schemas.ErrCodeInvalidStateTransition,
		schemas.ErrCodeInvalidComponent,
		schemas.ErrCodeWarrantyIneligible,
		schemas.ErrCodeEvidenceRequired,
		schemas.ErrCodeInvalidEvidenceRef,
		schemas.ErrCodeEventIDConflict,
	}
	assert.Len(t, allCodes, 29)
	seen := map[schemas.ErrorCode]bool{}
	for _, c := range allCodes {
		assert.True(t, c.IsValid())
		assert.False(t, seen[c], "duplicate code %s", c)
		seen[c] = true
	}
	assert.False(t, schemas.ErrorCode("UNKNOWN_CODE").IsValid())
}

func TestIsCanonicalUUID(t *testing.T) {
	t.Parallel()

	assert.True(t, schemas.IsCanonicalUUID("550e8400-e29b-41d4-a716-446655440000"))
	assert.True(t, schemas.IsCanonicalUUID("550E8400-E29B-41D4-A716-446655440000"))

	invalid := []string{
		"",
		"550e8400e29b41d4a716446655440000",
		"urn:uuid:550e8400-e29b-41d4-a716-446655440000",
		"{550e8400-e29b-41d4-a716-446655440000}",
		" 550e8400-e29b-41d4-a716-446655440000",
		"550e8400-e29b-41d4-a716-446655440000 ",
		"550e8400e-29b-41d4-a716-446655440000",
		"550e8400-e29b-41d4-a716-44665544000z",
	}
	for _, s := range invalid {
		assert.False(t, schemas.IsCanonicalUUID(s), "expected invalid UUID: %q", s)
	}
}

func TestCanonicalEvidenceIDsImmutable(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{}, schemas.CanonicalEvidenceIDs(nil))
	assert.Equal(t, []string{}, schemas.CanonicalEvidenceIDs([]string{}))

	orig := []string{testUUID3, testUUID1, testUUID2, testUUID1}
	got := schemas.CanonicalEvidenceIDs(orig)
	assert.Equal(t, []string{testUUID1, testUUID2, testUUID3}, got)
	assert.Equal(t, []string{testUUID3, testUUID1, testUUID2, testUUID1}, orig, "caller slice must not be mutated")
}

func validReplacementProposal() schemas.ResolutionProposal {
	draft := "We are preparing your replacement component."
	return schemas.ResolutionProposal{
		ProposalType: schemas.ProposalTypeShipReplacementComponent,
		Summary:      "Ship one replacement table leg from alternative warehouse.",
		Rationale:    "Warranty is eligible and the alternative warehouse has sufficient available stock.",
		SupportingFacts: []schemas.SupportingFact{
			{Key: "warranty.result", Value: json.RawMessage(`"ELIGIBLE"`), Source: "evaluate_warranty"},
			{Key: "inventory.quantityAvailable", Value: json.RawMessage(`5`), Source: "search_inventory"},
			{Key: "inventory.canFulfill", Value: json.RawMessage(`true`), Source: "search_inventory"},
			{Key: "inventory.meta", Value: json.RawMessage(`{"priority":2}`), Source: "search_inventory"},
			{Key: "inventory.warehouses", Value: json.RawMessage(`["WH-2"]`), Source: "search_inventory"},
		},
		EvidenceIDs:          []string{},
		Action:               json.RawMessage(`{"type":"SHIP_REPLACEMENT_COMPONENT","componentId":"` + testUUID1 + `","quantity":1,"sourceWarehouseId":"` + testUUID2 + `"}`),
		CustomerMessageDraft: &draft,
	}
}

func validTechnicianProposal() schemas.ResolutionProposal {
	return schemas.ResolutionProposal{
		ProposalType: schemas.ProposalTypeScheduleTechnician,
		Summary:      "Schedule a technician visit for damaged frame repair.",
		Rationale:    "Warranty is eligible and component requires technician installation in JKT-SOUTH.",
		SupportingFacts: []schemas.SupportingFact{
			{Key: "warranty.result", Value: json.RawMessage(`"ELIGIBLE"`), Source: "evaluate_warranty"},
			{Key: "slot.capacity", Value: json.RawMessage(`2`), Source: "search_service_slots"},
		},
		EvidenceIDs: []string{testUUID3},
		Action:      json.RawMessage(`{"type":"SCHEDULE_TECHNICIAN","serviceSlotId":"` + testUUID1 + `"}`),
	}
}

func TestValidateResolutionProposal(t *testing.T) {
	t.Parallel()

	v := schemas.NewValidator()

	t.Run("valid replacement with nil validator", func(t *testing.T) {
		t.Parallel()
		p := validReplacementProposal()
		require.NoError(t, schemas.ValidateResolutionProposal(nil, p, 1))
	})

	t.Run("valid technician ignores maxAffectedQty", func(t *testing.T) {
		t.Parallel()
		p := validTechnicianProposal()
		require.NoError(t, schemas.ValidateResolutionProposal(v, p, 1))
	})

	t.Run("evidenceIds marshals as empty array not null", func(t *testing.T) {
		t.Parallel()
		p := validReplacementProposal()
		raw, err := json.Marshal(p)
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"evidenceIds":[]`)
	})

	t.Run("boundary lengths", func(t *testing.T) {
		t.Parallel()
		p := validReplacementProposal()
		p.Summary = strings.Repeat("a", 10)
		p.Rationale = strings.Repeat("b", 10)
		d := strings.Repeat("c", 2000)
		p.CustomerMessageDraft = &d
		require.NoError(t, schemas.ValidateResolutionProposal(v, p, 0))

		p.Summary = strings.Repeat("a", 300)
		p.Rationale = strings.Repeat("b", 1000)
		require.NoError(t, schemas.ValidateResolutionProposal(v, p, 0))

		p.Summary = strings.Repeat("a", 9)
		assert.Error(t, schemas.ValidateResolutionProposal(v, p, 0))

		p.Summary = strings.Repeat("a", 301)
		assert.Error(t, schemas.ValidateResolutionProposal(v, p, 0))

		p = validReplacementProposal()
		p.Rationale = strings.Repeat("b", 9)
		assert.Error(t, schemas.ValidateResolutionProposal(v, p, 0))

		p.Rationale = strings.Repeat("b", 1001)
		assert.Error(t, schemas.ValidateResolutionProposal(v, p, 0))

		p = validReplacementProposal()
		tooLong := strings.Repeat("c", 2001)
		p.CustomerMessageDraft = &tooLong
		assert.Error(t, schemas.ValidateResolutionProposal(v, p, 0))
	})

	invalidCases := []struct {
		name           string
		mutate         func(*schemas.ResolutionProposal)
		maxAffectedQty int
	}{
		{
			name: "whitespace-only summary",
			mutate: func(p *schemas.ResolutionProposal) {
				p.Summary = "            "
			},
		},
		{
			name: "empty supportingFacts",
			mutate: func(p *schemas.ResolutionProposal) {
				p.SupportingFacts = []schemas.SupportingFact{}
			},
		},
		{
			name: "empty fact value",
			mutate: func(p *schemas.ResolutionProposal) {
				p.SupportingFacts[0].Value = json.RawMessage(``)
			},
		},
		{
			name: "null fact value",
			mutate: func(p *schemas.ResolutionProposal) {
				p.SupportingFacts[0].Value = json.RawMessage(`null`)
			},
		},
		{
			name: "invalid json fact value",
			mutate: func(p *schemas.ResolutionProposal) {
				p.SupportingFacts[0].Value = json.RawMessage(`{bad`)
			},
		},
		{
			name: "trailing token in fact value",
			mutate: func(p *schemas.ResolutionProposal) {
				p.SupportingFacts[0].Value = json.RawMessage(`"ELIGIBLE" true`)
			},
		},
		{
			name: "non-canonical evidence UUID",
			mutate: func(p *schemas.ResolutionProposal) {
				p.EvidenceIDs = []string{"urn:uuid:" + testUUID1}
			},
		},
		{
			name: "discriminator mismatch",
			mutate: func(p *schemas.ResolutionProposal) {
				p.Action = json.RawMessage(`{"type":"SCHEDULE_TECHNICIAN","serviceSlotId":"` + testUUID1 + `"}`)
			},
		},
		{
			name: "unknown action field",
			mutate: func(p *schemas.ResolutionProposal) {
				p.Action = json.RawMessage(`{"type":"SHIP_REPLACEMENT_COMPONENT","componentId":"` + testUUID1 + `","quantity":1,"sourceWarehouseId":"` + testUUID2 + `","extra":true}`)
			},
		},
		{
			name: "wrong-case key componentid",
			mutate: func(p *schemas.ResolutionProposal) {
				p.Action = json.RawMessage(`{"type":"SHIP_REPLACEMENT_COMPONENT","componentid":"` + testUUID1 + `","quantity":1,"sourceWarehouseId":"` + testUUID2 + `"}`)
			},
		},
		{
			name: "duplicate key in action",
			mutate: func(p *schemas.ResolutionProposal) {
				p.Action = json.RawMessage(`{"type":"SHIP_REPLACEMENT_COMPONENT","componentId":"` + testUUID1 + `","quantity":1,"quantity":1,"sourceWarehouseId":"` + testUUID2 + `"}`)
			},
		},
		{
			name: "trailing tokens in action",
			mutate: func(p *schemas.ResolutionProposal) {
				p.Action = json.RawMessage(`{"type":"SHIP_REPLACEMENT_COMPONENT","componentId":"` + testUUID1 + `","quantity":1,"sourceWarehouseId":"` + testUUID2 + `"} {}`)
			},
		},
		{
			name: "non-object action array",
			mutate: func(p *schemas.ResolutionProposal) {
				p.Action = json.RawMessage(`[]`)
			},
		},
		{
			name: "float quantity 1.5",
			mutate: func(p *schemas.ResolutionProposal) {
				p.Action = json.RawMessage(`{"type":"SHIP_REPLACEMENT_COMPONENT","componentId":"` + testUUID1 + `","quantity":1.5,"sourceWarehouseId":"` + testUUID2 + `"}`)
			},
		},
		{
			name: "float quantity 1.0",
			mutate: func(p *schemas.ResolutionProposal) {
				p.Action = json.RawMessage(`{"type":"SHIP_REPLACEMENT_COMPONENT","componentId":"` + testUUID1 + `","quantity":1.0,"sourceWarehouseId":"` + testUUID2 + `"}`)
			},
		},
		{
			name: "string quantity",
			mutate: func(p *schemas.ResolutionProposal) {
				p.Action = json.RawMessage(`{"type":"SHIP_REPLACEMENT_COMPONENT","componentId":"` + testUUID1 + `","quantity":"1","sourceWarehouseId":"` + testUUID2 + `"}`)
			},
		},
		{
			name: "zero quantity",
			mutate: func(p *schemas.ResolutionProposal) {
				p.Action = json.RawMessage(`{"type":"SHIP_REPLACEMENT_COMPONENT","componentId":"` + testUUID1 + `","quantity":0,"sourceWarehouseId":"` + testUUID2 + `"}`)
			},
		},
		{
			name: "quantity exceeds affectedQuantity",
			mutate: func(p *schemas.ResolutionProposal) {
				p.Action = json.RawMessage(`{"type":"SHIP_REPLACEMENT_COMPONENT","componentId":"` + testUUID1 + `","quantity":3,"sourceWarehouseId":"` + testUUID2 + `"}`)
			},
			maxAffectedQty: 2,
		},
		{
			name: "technician extra field",
			mutate: func(p *schemas.ResolutionProposal) {
				p.ProposalType = schemas.ProposalTypeScheduleTechnician
				p.Action = json.RawMessage(`{"type":"SCHEDULE_TECHNICIAN","serviceSlotId":"` + testUUID1 + `","notes":"hi"}`)
			},
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := validReplacementProposal()
			tc.mutate(&p)
			err := schemas.ValidateResolutionProposal(v, p, tc.maxAffectedQty)
			require.Error(t, err)
		})
	}
}

func TestProposalDetailDuplicateAndErrorDetailDecoding(t *testing.T) {
	t.Parallel()

	var pOmitted schemas.ProposalDetail
	require.NoError(t, json.Unmarshal([]byte(`{"id":"`+testUUID1+`","proposalType":"SCHEDULE_TECHNICIAN","status":"PENDING_APPROVAL"}`), &pOmitted))
	assert.Nil(t, pOmitted.Duplicate)
	assert.False(t, pOmitted.IsDuplicate())

	var pFalse schemas.ProposalDetail
	require.NoError(t, json.Unmarshal([]byte(`{"id":"`+testUUID1+`","duplicate":false}`), &pFalse))
	require.NotNil(t, pFalse.Duplicate)
	assert.False(t, pFalse.IsDuplicate())

	var pTrue schemas.ProposalDetail
	require.NoError(t, json.Unmarshal([]byte(`{"id":"`+testUUID1+`","duplicate":true}`), &pTrue))
	require.NotNil(t, pTrue.Duplicate)
	assert.True(t, pTrue.IsDuplicate())

	rawInv, err := json.Marshal(schemas.InventorySearchRequest{
		CaseID:              testUUID1,
		ComponentID:         testUUID2,
		Quantity:            1,
		IncludeAlternatives: false,
	})
	require.NoError(t, err)
	assert.Contains(t, string(rawInv), `"includeAlternatives":false`)

	var env schemas.ErrorEnvelope
	require.NoError(t, json.Unmarshal([]byte(`{"error":{"code":"VALIDATION_ERROR","message":"bad","details":[{"field":"caseId","message":"must be uuid"},{"message":"general"}],"requestId":"`+testUUID1+`"}}`), &env))
	assert.Equal(t, schemas.ErrCodeValidationError, env.Error.Code)
	assert.Len(t, env.Error.Details, 2)
	assert.Equal(t, "caseId", env.Error.Details[0]["field"])
	assert.Equal(t, "general", env.Error.Details[1]["message"])
}

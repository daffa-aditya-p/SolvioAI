package schemas

import "time"

// CaseContext matches components/schemas/CaseContext.
// Note: the wire field is singular "evidence", unlike public CaseDetail ("evidences").
type CaseContext struct {
	Case      CaseContextCase      `json:"case"`
	Order     CaseContextOrder     `json:"order"`
	OrderItem CaseContextOrderItem `json:"orderItem"`
	Evidence  []EvidenceMetadata   `json:"evidence"`
}

// CaseContextCase holds case metadata inside CaseContext.
type CaseContextCase struct {
	ID                    string        `json:"id"`
	CaseNumber            string        `json:"caseNumber"`
	CaseType              CaseType      `json:"caseType"`
	Description           string        `json:"description"`
	Status                CaseStatus    `json:"status"`
	ComponentID           *string       `json:"componentId"`
	AffectedQuantity      int           `json:"affectedQuantity"`
	RequestedEvidenceType *EvidenceType `json:"requestedEvidenceType"`
	EvidenceRequestNote   *string       `json:"evidenceRequestNote"`
}

// CaseContextOrder holds PII-free order metadata inside CaseContext.
type CaseContextOrder struct {
	ID              string     `json:"id"`
	OrderNumber     string     `json:"orderNumber"`
	PurchasedAt     time.Time  `json:"purchasedAt"`
	DeliveredAt     *time.Time `json:"deliveredAt"`
	ServiceAreaCode string     `json:"serviceAreaCode"`
}

// CaseContextOrderItem holds product and BOM component metadata inside CaseContext.
type CaseContextOrderItem struct {
	ID         string         `json:"id"`
	Quantity   int            `json:"quantity"`
	Product    ProductRef     `json:"product"`
	Components []ComponentRef `json:"components"`
}

// ProductRef identifies the ordered product inside CaseContext.
type ProductRef struct {
	ID       string `json:"id"`
	SKU      string `json:"sku"`
	Name     string `json:"name"`
	Category string `json:"category"`
}

// ComponentRef matches components/schemas/ComponentRef.
type ComponentRef struct {
	ID                 string `json:"id"`
	SKU                string `json:"sku"`
	Name               string `json:"name"`
	QuantityPerProduct int    `json:"quantityPerProduct"`
	RequiresTechnician bool   `json:"requiresTechnician"`
}

// EvidenceMetadata holds non-binary metadata for an uploaded evidence file.
type EvidenceMetadata struct {
	ID            string       `json:"id"`
	EvidenceType  EvidenceType `json:"evidenceType"`
	MimeType      string       `json:"mimeType"`
	FileSizeBytes int64        `json:"fileSizeBytes"`
	UploadedAt    time.Time    `json:"uploadedAt"`
}

// EvidenceStatusResponse matches components/schemas/EvidenceStatusResponse.
type EvidenceStatusResponse struct {
	CaseType              CaseType       `json:"caseType"`
	Satisfied             bool           `json:"satisfied"`
	RequiredEvidence      []EvidenceType `json:"requiredEvidence"`
	AvailableEvidence     []EvidenceType `json:"availableEvidence"`
	MissingEvidence       []EvidenceType `json:"missingEvidence"`
	RequestedEvidenceType *EvidenceType  `json:"requestedEvidenceType"`
	InstructionForAgent   string         `json:"instructionForAgent"`
}

// WarrantyEvaluateRequest matches components/schemas/WarrantyEvaluateRequest.
type WarrantyEvaluateRequest struct {
	CaseID string `json:"caseId" validate:"required,uuid"`
}

// WarrantyEvaluateResponse matches components/schemas/WarrantyEvaluateResponse.
type WarrantyEvaluateResponse struct {
	Result         WarrantyResult `json:"result"`
	PolicyID       *string        `json:"policyId"`
	ReasonCode     string         `json:"reasonCode"`
	Reason         string         `json:"reason"`
	WarrantyEndsAt *time.Time     `json:"warrantyEndsAt"`
}

// InventorySearchRequest matches components/schemas/InventorySearchRequest.
// IncludeAlternatives intentionally omits omitempty so explicit false is sent.
type InventorySearchRequest struct {
	CaseID               string  `json:"caseId" validate:"required,uuid"`
	ComponentID          string  `json:"componentId" validate:"required,uuid"`
	Quantity             int     `json:"quantity" validate:"required,gt=0"`
	PreferredWarehouseID *string `json:"preferredWarehouseId,omitempty" validate:"omitempty,uuid"`
	IncludeAlternatives  bool    `json:"includeAlternatives"`
}

// InventorySearchResponse matches components/schemas/InventorySearchResponse.
type InventorySearchResponse struct {
	ComponentID       string               `json:"componentId"`
	RequestedQuantity int                  `json:"requestedQuantity"`
	Candidates        []InventoryCandidate `json:"candidates"`
}

// InventoryCandidate represents a warehouse stock entry returned by search_inventory.
type InventoryCandidate struct {
	WarehouseID       string `json:"warehouseId"`
	WarehouseCode     string `json:"warehouseCode"`
	WarehouseName     string `json:"warehouseName"`
	ServiceAreaCode   string `json:"serviceAreaCode"`
	QuantityAvailable int    `json:"quantityAvailable"`
	CanFulfill        bool   `json:"canFulfill"`
	Priority          int    `json:"priority"`
}

// ServiceSlotSearchRequest matches components/schemas/ServiceSlotSearchRequest.
type ServiceSlotSearchRequest struct {
	CaseID          string  `json:"caseId" validate:"required,uuid"`
	ServiceAreaCode string  `json:"serviceAreaCode" validate:"required"`
	FromDate        string  `json:"fromDate" validate:"required"`
	ToDate          string  `json:"toDate" validate:"required"`
	SkillCode       *string `json:"skillCode,omitempty"`
}

// ServiceSlotSearchResponse matches components/schemas/ServiceSlotSearchResponse.
type ServiceSlotSearchResponse struct {
	Slots []ServiceSlotCandidate `json:"slots"`
}

// ServiceSlotCandidate represents an available technician slot.
type ServiceSlotCandidate struct {
	ServiceSlotID     string    `json:"serviceSlotId"`
	ServiceAreaCode   string    `json:"serviceAreaCode"`
	StartsAt          time.Time `json:"startsAt"`
	EndsAt            time.Time `json:"endsAt"`
	AvailableCapacity int       `json:"availableCapacity"`
}

// EvidenceRequestCreate matches components/schemas/EvidenceRequestCreate.
type EvidenceRequestCreate struct {
	RequestType               EvidenceType `json:"requestType" validate:"required,oneof=DAMAGE_PHOTO COMPONENT_PHOTO ORDER_LABEL OTHER"`
	MessageForCustomerService string       `json:"messageForCustomerService" validate:"required,min=5,max=500"`
}

// EvidenceRequestResponse matches the inline 200 response schema for
// POST /internal/v1/agent-tools/cases/{caseId}/evidence-requests.
type EvidenceRequestResponse struct {
	Recorded              bool          `json:"recorded"`
	CaseStatus            CaseStatus    `json:"caseStatus"`
	RequestedEvidenceType *EvidenceType `json:"requestedEvidenceType"`
}

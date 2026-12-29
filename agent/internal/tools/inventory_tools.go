package tools

import (
	"fmt"
	"strings"

	adkagent "google.golang.org/adk/agent"
	adktool "google.golang.org/adk/tool"
	"google.golang.org/adk/tool/functiontool"

	"solvio-agent/internal/schemas"
)

// SearchInventoryArgs holds input arguments for search_inventory.
type SearchInventoryArgs struct {
	CaseID               string  `json:"caseId" jsonschema:"Canonical UUID of the active case."`
	ComponentID          string  `json:"componentId" jsonschema:"Canonical UUID of a component from the order item's BOM."`
	Quantity             int     `json:"quantity" jsonschema:"Required replacement quantity (must be >= 1)."`
	PreferredWarehouseID *string `json:"preferredWarehouseId,omitempty" jsonschema:"Optional preferred warehouse UUID."`
	IncludeAlternatives  bool    `json:"includeAlternatives" jsonschema:"Set false first to check preferred/local warehouse; set true when replanning across alternative warehouses."`
}

// SearchInventoryToolResult wraps InventorySearchResponse with transparent
// zero-stock filtering metadata (live backend returns 0-stock rows on includeAlternatives=true).
type SearchInventoryToolResult struct {
	ComponentID           string                       `json:"componentId"`
	RequestedQuantity     int                          `json:"requestedQuantity"`
	IncludeAlternatives   bool                         `json:"includeAlternatives"`
	Candidates            []schemas.InventoryCandidate `json:"candidates"`
	FilteredOutZeroStock  int                          `json:"filteredOutZeroStock"`
	TotalWarehousesLooked int                          `json:"totalWarehousesLooked"`
}

func (r *Registry) newSearchInventoryTool() (adktool.Tool, error) {
	return functiontool.New(functiontool.Config{
		Name:        ToolSearchInventory,
		Description: "Read-only warehouse stock search (never reserves stock). Always call with includeAlternatives=false first; if no fulfillable warehouse is returned, emit REPLANNING_STARTED and call again with includeAlternatives=true. Only warehouses with canFulfill=true are returned in candidates.",
	}, func(ctx adkagent.ToolContext, args SearchInventoryArgs) (SearchInventoryToolResult, error) {
		st, err := r.resolveState(ctx)
		if err != nil {
			return SearchInventoryToolResult{}, err
		}
		return withToolLock(st, func() (SearchInventoryToolResult, error) {
			caseID, err := r.verifyCaseBinding(st, args.CaseID)
			if err != nil {
				r.emitToolFailed(ctx, st, ToolSearchInventory, err, map[string]any{"reason": "case_binding_failed"})
				return SearchInventoryToolResult{}, err
			}

			componentID := strings.TrimSpace(args.ComponentID)
			if !schemas.IsCanonicalUUID(componentID) {
				err := fmt.Errorf("VALIDATION_ERROR: componentId must be a canonical 36-char UUID")
				r.emitToolFailed(ctx, st, ToolSearchInventory, err, nil)
				return SearchInventoryToolResult{}, err
			}

			// Enforce BOM-only rule deterministically once CaseContext is loaded.
			if st.HasCaseContext() {
				if _, inBOM := st.IsComponentInBOM(componentID); !inBOM {
					err := fmt.Errorf("INVALID_COMPONENT: componentId %s is not in the active order item's BOM", componentID)
					r.emitToolFailed(ctx, st, ToolSearchInventory, err, map[string]any{"componentId": componentID})
					return SearchInventoryToolResult{}, err
				}
				if pinned := st.GetCaseComponentID(); pinned != nil && *pinned != componentID {
					err := fmt.Errorf("INVALID_COMPONENT: componentId %s does not match case.componentId %s", componentID, *pinned)
					r.emitToolFailed(ctx, st, ToolSearchInventory, err, map[string]any{"componentId": componentID})
					return SearchInventoryToolResult{}, err
				}
			}

			if args.Quantity < 1 {
				err := fmt.Errorf("VALIDATION_ERROR: quantity must be >= 1")
				r.emitToolFailed(ctx, st, ToolSearchInventory, err, nil)
				return SearchInventoryToolResult{}, err
			}

			var prefWH *string
			if args.PreferredWarehouseID != nil && strings.TrimSpace(*args.PreferredWarehouseID) != "" {
				trimmedWH := strings.TrimSpace(*args.PreferredWarehouseID)
				if !schemas.IsCanonicalUUID(trimmedWH) {
					err := fmt.Errorf("VALIDATION_ERROR: preferredWarehouseId must be a canonical 36-char UUID")
					r.emitToolFailed(ctx, st, ToolSearchInventory, err, nil)
					return SearchInventoryToolResult{}, err
				}
				prefWH = &trimmedWH
			}

			req := schemas.InventorySearchRequest{
				CaseID:               caseID,
				ComponentID:          componentID,
				Quantity:             args.Quantity,
				PreferredWarehouseID: prefWH,
				IncludeAlternatives:  args.IncludeAlternatives,
			}

			r.emitToolStarted(ctx, st, ToolSearchInventory)
			resp, err := r.client.SearchInventory(ctx, req)
			if err != nil {
				r.emitToolFailed(ctx, st, ToolSearchInventory, err, map[string]any{
					"componentId":         componentID,
					"includeAlternatives": args.IncludeAlternatives,
				})
				r.maybeRecordFatalCoreError(st, ToolSearchInventory, err)
				return SearchInventoryToolResult{}, fmt.Errorf("%s", formatToolError(err, r.redactor))
			}

			// Live SolvioAI-Backend returns 0-stock warehouses on includeAlternatives=true.
			// Filter alternative searches strictly to canFulfill == true, while preserving
			// preferred-warehouse zero-stock readout when includeAlternatives == false so
			// KITO and operators can see which preferred warehouse ran out of stock.
			fulfillable := make([]schemas.InventoryCandidate, 0, len(resp.Candidates))
			returnedCandidates := make([]schemas.InventoryCandidate, 0, len(resp.Candidates))
			filteredOut := 0
			for _, cand := range resp.Candidates {
				if cand.CanFulfill && cand.QuantityAvailable >= args.Quantity {
					fulfillable = append(fulfillable, cand)
					returnedCandidates = append(returnedCandidates, cand)
				} else {
					filteredOut++
					if !args.IncludeAlternatives {
						returnedCandidates = append(returnedCandidates, cand)
					}
				}
			}

			st.RecordInventorySearch(req, resp, fulfillable)

			var summary string
			switch {
			case len(fulfillable) > 0 && !args.IncludeAlternatives:
				summary = fmt.Sprintf("Preferred inventory check found %d fulfillable warehouse(s) for qty %d", len(fulfillable), args.Quantity)
			case len(fulfillable) > 0 && args.IncludeAlternatives:
				summary = fmt.Sprintf("Alternative inventory search found %d fulfillable warehouse(s) (filtered %d insufficient)", len(fulfillable), filteredOut)
			case !args.IncludeAlternatives:
				summary = "Preferred warehouse out of stock; alternatives required"
				st.RecordBusinessResult("Preferred warehouse out of stock")
			default:
				summary = "Insufficient stock across all alternative warehouses"
				st.RecordBusinessResult("Insufficient stock across all warehouses")
			}

			r.emitToolSucceeded(ctx, st, ToolSearchInventory, summary, map[string]any{
				"componentId":           componentID,
				"requestedQuantity":     args.Quantity,
				"includeAlternatives":   args.IncludeAlternatives,
				"fulfillableCount":      len(fulfillable),
				"filteredOutZeroStock":  filteredOut,
				"totalWarehousesLooked": len(resp.Candidates),
			})

			return SearchInventoryToolResult{
				ComponentID:           resp.ComponentID,
				RequestedQuantity:     resp.RequestedQuantity,
				IncludeAlternatives:   args.IncludeAlternatives,
				Candidates:            returnedCandidates,
				FilteredOutZeroStock:  filteredOut,
				TotalWarehousesLooked: len(resp.Candidates),
			}, nil
		})
	})
}

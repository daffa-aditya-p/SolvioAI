package tools

import (
	"fmt"
	"strings"
	"time"

	adkagent "google.golang.org/adk/agent"
	adktool "google.golang.org/adk/tool"
	"google.golang.org/adk/tool/functiontool"

	"solvio-agent/internal/schemas"
)

const defaultSlotSearchWindow = 45 * 24 * time.Hour

// SearchServiceSlotsArgs holds input arguments for search_service_slots.
type SearchServiceSlotsArgs struct {
	CaseID          string  `json:"caseId" jsonschema:"Canonical UUID of the active case."`
	ServiceAreaCode string  `json:"serviceAreaCode,omitempty" jsonschema:"Service area code from order.serviceAreaCode (defaults to loaded case order serviceAreaCode)."`
	FromDate        string  `json:"fromDate,omitempty" jsonschema:"Start of search window in ISO-8601 UTC (defaults to current UTC time)."`
	ToDate          string  `json:"toDate,omitempty" jsonschema:"End of search window in ISO-8601 UTC (defaults to now + 45 days UTC)."`
	SkillCode       *string `json:"skillCode,omitempty" jsonschema:"Optional technician skill filter (e.g. FURNITURE_TECH)."`
}

func (r *Registry) newSearchServiceSlotsTool() (adktool.Tool, error) {
	return functiontool.New(functiontool.Config{
		Name:        ToolSearchServiceSlots,
		Description: "Read-only technician slot search (never books a slot). Defaults to window [now, now+45d] UTC and returns only slots with availableCapacity > 0.",
	}, func(ctx adkagent.ToolContext, args SearchServiceSlotsArgs) (schemas.ServiceSlotSearchResponse, error) {
		st, err := r.resolveState(ctx)
		if err != nil {
			return schemas.ServiceSlotSearchResponse{}, err
		}
		return withToolLock(st, func() (schemas.ServiceSlotSearchResponse, error) {
			caseID, err := r.verifyCaseBinding(st, args.CaseID)
			if err != nil {
				r.emitToolFailed(ctx, st, ToolSearchServiceSlots, err, map[string]any{"reason": "case_binding_failed"})
				return schemas.ServiceSlotSearchResponse{}, err
			}

			area := strings.TrimSpace(args.ServiceAreaCode)
			if area == "" && st.HasCaseContext() {
				area = st.GetOrderServiceArea()
			}
			if area == "" {
				err := fmt.Errorf("VALIDATION_ERROR: serviceAreaCode is required")
				r.emitToolFailed(ctx, st, ToolSearchServiceSlots, err, nil)
				return schemas.ServiceSlotSearchResponse{}, err
			}

			now := r.now().UTC()
			fromDate := strings.TrimSpace(args.FromDate)
			if fromDate == "" {
				fromDate = now.Format(time.RFC3339)
			}
			toDate := strings.TrimSpace(args.ToDate)
			if toDate == "" {
				toDate = now.Add(defaultSlotSearchWindow).Format(time.RFC3339)
			}

			if _, err := time.Parse(time.RFC3339Nano, fromDate); err != nil {
				err = fmt.Errorf("VALIDATION_ERROR: fromDate must be a valid RFC3339 timestamp")
				r.emitToolFailed(ctx, st, ToolSearchServiceSlots, err, nil)
				return schemas.ServiceSlotSearchResponse{}, err
			}
			fromParsed, _ := time.Parse(time.RFC3339Nano, fromDate)
			toParsed, err := time.Parse(time.RFC3339Nano, toDate)
			if err != nil {
				err = fmt.Errorf("VALIDATION_ERROR: toDate must be a valid RFC3339 timestamp")
				r.emitToolFailed(ctx, st, ToolSearchServiceSlots, err, nil)
				return schemas.ServiceSlotSearchResponse{}, err
			}
			if toParsed.Before(fromParsed) {
				err = fmt.Errorf("VALIDATION_ERROR: fromDate must be earlier than or equal to toDate")
				r.emitToolFailed(ctx, st, ToolSearchServiceSlots, err, nil)
				return schemas.ServiceSlotSearchResponse{}, err
			}

			var skill *string
			if args.SkillCode != nil && strings.TrimSpace(*args.SkillCode) != "" {
				s := strings.TrimSpace(*args.SkillCode)
				skill = &s
			}

			req := schemas.ServiceSlotSearchRequest{
				CaseID:          caseID,
				ServiceAreaCode: area,
				FromDate:        fromDate,
				ToDate:          toDate,
				SkillCode:       skill,
			}

			r.emitToolStarted(ctx, st, ToolSearchServiceSlots)
			resp, err := r.client.SearchServiceSlots(ctx, req)
			if err != nil {
				r.emitToolFailed(ctx, st, ToolSearchServiceSlots, err, map[string]any{"serviceAreaCode": area})
				r.maybeRecordFatalCoreError(st, ToolSearchServiceSlots, err)
				return schemas.ServiceSlotSearchResponse{}, fmt.Errorf("%s", formatToolError(err, r.redactor))
			}

			// Defensively filter out zero-capacity slots even if a backend returns them.
			available := make([]schemas.ServiceSlotCandidate, 0, len(resp.Slots))
			filteredOut := 0
			for _, slot := range resp.Slots {
				if slot.AvailableCapacity > 0 {
					available = append(available, slot)
				} else {
					filteredOut++
				}
			}
			st.RecordServiceSlots(resp, available)

			summary := fmt.Sprintf("Found %d available technician slot(s) in %s", len(available), area)
			if len(available) == 0 {
				summary = fmt.Sprintf("Technician slots unavailable in %s for requested window", area)
				st.RecordBusinessResult(fmt.Sprintf("No available service slots in %s", area))
			}
			r.emitToolSucceeded(ctx, st, ToolSearchServiceSlots, summary, map[string]any{
				"serviceAreaCode": area,
				"fromDate":        fromDate,
				"toDate":          toDate,
				"availableCount":  len(available),
				"filteredOutFull": filteredOut,
			})

			return schemas.ServiceSlotSearchResponse{Slots: available}, nil
		})
	})
}

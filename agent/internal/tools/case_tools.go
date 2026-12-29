package tools

import (
	"fmt"

	adkagent "google.golang.org/adk/agent"
	adktool "google.golang.org/adk/tool"
	"google.golang.org/adk/tool/functiontool"

	"solvio-agent/internal/schemas"
)

// GetCaseContextArgs holds input arguments for get_case_context.
type GetCaseContextArgs struct {
	CaseID string `json:"caseId" jsonschema:"Canonical UUID of the active case being investigated."`
}

func (r *Registry) newGetCaseContextTool() (adktool.Tool, error) {
	return functiontool.New(functiontool.Config{
		Name:        ToolGetCaseContext,
		Description: "Fetch PII-free case context including order metadata, product BOM components, affected quantity, and evidence metadata (no binary images or customer PII). Call this first.",
	}, func(ctx adkagent.ToolContext, args GetCaseContextArgs) (schemas.CaseContext, error) {
		st, err := r.resolveState(ctx)
		if err != nil {
			return schemas.CaseContext{}, err
		}
		return withToolLock(st, func() (schemas.CaseContext, error) {
			caseID, err := r.verifyCaseBinding(st, args.CaseID)
			if err != nil {
				r.emitToolFailed(ctx, st, ToolGetCaseContext, err, map[string]any{"reason": "case_binding_failed"})
				return schemas.CaseContext{}, err
			}

			r.emitToolStarted(ctx, st, ToolGetCaseContext)
			resp, err := r.client.GetCaseContext(ctx, caseID)
			if err != nil {
				r.emitToolFailed(ctx, st, ToolGetCaseContext, err, nil)
				r.maybeRecordFatalCoreError(st, ToolGetCaseContext, err)
				return schemas.CaseContext{}, fmt.Errorf("%s", formatToolError(err, r.redactor))
			}

			st.RecordCaseContext(resp)
			r.emitToolSucceeded(ctx, st, ToolGetCaseContext,
				fmt.Sprintf("Loaded case context for %s (%s, %d BOM components, %d evidence files)",
					resp.Case.CaseNumber, resp.Case.CaseType, len(resp.OrderItem.Components), len(resp.Evidence)),
				map[string]any{
					"caseType":         resp.Case.CaseType,
					"caseStatus":       resp.Case.Status,
					"affectedQuantity": resp.Case.AffectedQuantity,
					"serviceAreaCode":  resp.Order.ServiceAreaCode,
					"bomCount":         len(resp.OrderItem.Components),
					"evidenceCount":    len(resp.Evidence),
				},
			)
			return *resp, nil
		})
	})
}

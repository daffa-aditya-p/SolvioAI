package tools

import (
	"fmt"

	adkagent "google.golang.org/adk/agent"
	adktool "google.golang.org/adk/tool"
	"google.golang.org/adk/tool/functiontool"

	"solvio-agent/internal/schemas"
)

// EvaluateWarrantyArgs holds input arguments for evaluate_warranty.
type EvaluateWarrantyArgs struct {
	CaseID string `json:"caseId" jsonschema:"Canonical UUID of the active case."`
}

func (r *Registry) newEvaluateWarrantyTool() (adktool.Tool, error) {
	return functiontool.New(functiontool.Config{
		Name:        ToolEvaluateWarranty,
		Description: "Run Core Backend's authoritative warranty eligibility check. Never calculate warranty dates yourself or override this result; only ELIGIBLE may proceed to a proposal.",
	}, func(ctx adkagent.ToolContext, args EvaluateWarrantyArgs) (schemas.WarrantyEvaluateResponse, error) {
		st, err := r.resolveState(ctx)
		if err != nil {
			return schemas.WarrantyEvaluateResponse{}, err
		}
		return withToolLock(st, func() (schemas.WarrantyEvaluateResponse, error) {
			caseID, err := r.verifyCaseBinding(st, args.CaseID)
			if err != nil {
				r.emitToolFailed(ctx, st, ToolEvaluateWarranty, err, map[string]any{"reason": "case_binding_failed"})
				return schemas.WarrantyEvaluateResponse{}, err
			}

			r.emitToolStarted(ctx, st, ToolEvaluateWarranty)
			resp, err := r.client.EvaluateWarranty(ctx, caseID)
			if err != nil {
				r.emitToolFailed(ctx, st, ToolEvaluateWarranty, err, nil)
				r.maybeRecordFatalCoreError(st, ToolEvaluateWarranty, err)
				return schemas.WarrantyEvaluateResponse{}, fmt.Errorf("%s", formatToolError(err, r.redactor))
			}

			st.RecordWarranty(resp)
			summary := fmt.Sprintf("Warranty evaluation result: %s (%s)", resp.Result, resp.ReasonCode)
			if resp.Result != schemas.WarrantyResultEligible {
				summary = fmt.Sprintf("Warranty %s (%s); manual review required", resp.Result, resp.ReasonCode)
				st.RecordBusinessResult(fmt.Sprintf("Warranty %s (%s)", resp.Result, resp.ReasonCode))
			}

			details := map[string]any{
				"result":     resp.Result,
				"reasonCode": resp.ReasonCode,
			}
			if resp.PolicyID != nil {
				details["policyId"] = *resp.PolicyID
			}
			if resp.WarrantyEndsAt != nil {
				details["warrantyEndsAt"] = resp.WarrantyEndsAt.UTC().Format("2006-01-02T15:04:05Z")
			}

			r.emitToolSucceeded(ctx, st, ToolEvaluateWarranty, summary, details)
			return *resp, nil
		})
	})
}

package server

import (
	"context"
	"strings"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// anomaliesTools are the tools over detected anomalies.
func (h *handlers) anomaliesTools() []toolDef {
	return []toolDef{
		{
			name: "list_anomalies", title: "List anomalies", command: "anomaly list", summary: "List detected cost anomalies",
			capability: costnative.APITokenCapabilityViewAnomalies, page: longPage, everyWorkspace: true,
			description: "List detected cost anomalies, newest first, with expected and actual cost, dated from start_date to end_date when given. type is spike, newSpend or lastingIncrease, a cost that rose about startDate and stayed, costs per day. For a lasting increase, riseSplit holds the parts of the rise a day, and mainPart the one over half and its percent. No mainPart: no one part explains it. Without workspace_id an organization token reads every workspace.",
			columns:     []string{"anomalyDate", "id", "severity", "serviceName", "actualCost", "expectedCost", "currency", "type", "status", "connectionId", "riseStartDate", "deviationPercent", "region", "mainPart", "resourceContributors", "skuContributors", "attributedResourceId", "attributedSku", "description", "ownerSegmentId", "workspaceId"},
			readsOne:    "anomaly_id",
			call:        list(h, h.listAnomalies),
		},
		{
			name: "update_anomaly", title: "Update anomaly", command: "anomaly update", summary: "Acknowledge, archive, ignore or reopen an anomaly", effect: updates, changes: "an anomaly's status",
			capability:  costnative.APITokenCapabilityAcknowledgeAnomaly,
			description: "Set the status of a cost anomaly, as list_anomalies names it, whatever it is now, and return the anomaly: acknowledged once someone looks into it, archived when it is dealt with, ignored with the reason it does not matter, open to put it back. Detection then leaves the status alone.",
			call:        tool(h.updateAnomaly),
		},
	}
}

type ListAnomaliesInput struct {
	WorkspaceArg
	AnomalyID string `json:"anomaly_id,omitempty" jsonschema:"only this anomaly, whole; the other arguments do not apply"`
	Dates
	Severities    []costnative.AnomalySeverity `json:"severities,omitempty" jsonschema:"only anomalies of one of these; every severity when omitted"`
	ConnectionIDs []string                     `json:"connection_ids,omitempty" jsonschema:"only anomalies of any of these connections (prv_...), from list_connections, not the cloud provider's account numbers"`
	Statuses      []costnative.AnomalyStatus   `json:"statuses,omitempty" jsonschema:"only anomalies in one of these; every status when omitted"`
	PageArg
	LimitArg
}

func (h *handlers) listAnomalies(ctx context.Context, in ListAnomaliesInput) (Page[costnative.Anomaly], error) {
	if in.AnomalyID != "" {
		return one(h.client.GetAnomaly(ctx, in.AnomalyID))
	}
	return listed(h.client.ListAnomalies(ctx, costnative.ListAnomaliesParams{
		WorkspaceID:   h.client.ResolveWorkspace(in.WorkspaceID),
		ConnectionIDs: in.ConnectionIDs, Severities: in.Severities, Statuses: in.Statuses,
		StartDate: string(in.StartDate), EndDate: string(in.EndDate), Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize),
	}))
}

var errIgnoreReason = refusal("ignoring an anomaly needs an ignore_reason, and only ignoring takes one")

type UpdateAnomalyInput struct {
	AnomalyID    string                   `json:"anomaly_id" jsonschema:"the anomaly, as list_anomalies names it"`
	Status       costnative.AnomalyStatus `json:"status,omitempty" jsonschema:"the status to set"`
	IgnoreReason string                   `json:"ignore_reason,omitempty" jsonschema:"why the anomaly is ignored, at most 500 characters; given when status is ignored and only then"`
}

func (h *handlers) updateAnomaly(ctx context.Context, in UpdateAnomalyInput) (*costnative.Anomaly, error) {
	if in.Status == "" && strings.TrimSpace(in.IgnoreReason) == "" {
		return nil, errNothingToChange
	}
	if (in.Status == costnative.AnomalyStatusIgnored) != (strings.TrimSpace(in.IgnoreReason) != "") {
		return nil, errIgnoreReason
	}
	return h.client.UpdateAnomaly(ctx, in.AnomalyID, costnative.UpdateAnomalyRequest{Status: optional(in.Status), IgnoreReason: setOrKeep(in.IgnoreReason)})
}

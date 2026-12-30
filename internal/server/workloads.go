package server

import (
	"context"

	"github.com/costnative/costnative-cli/internal/costnative"
)

// workloadsTools are the tools over Kubernetes and BigQuery workloads.
func (h *handlers) workloadsTools() []toolDef {
	return []toolDef{
		{
			name: "get_kubernetes_efficiency", title: "Get Kubernetes efficiency", command: "kubernetes get-efficiency", summary: "Compare Kubernetes use with what was requested",
			capability:  costnative.APITokenCapabilityViewCosts,
			description: "Read a workspace's Kubernetes cost, idle cost and CPU and memory used and peak against requested over a date range, per the one thing group_by names, largest cost first. isTruncated says the smallest rows were left out, past 500 or past what one answer holds: narrow it with filter. Figures leave out the unconverted spend and the days before historyStartDate.",
			example:     args{"group_by": "cluster", "start_date": exampleStart, "end_date": exampleEnd},
			call:        tool(h.getKubernetesEfficiency),
		},
		{
			name: "list_bigquery_jobs", title: "List BigQuery jobs", command: "bigquery list-jobs", summary: "List what BigQuery jobs cost",
			capability: costnative.APITokenCapabilityViewCosts, page: longPage,
			description: "List what a workspace's BigQuery query jobs cost over at most 35 days, job by job or per value of a label, with slot-hours, TiB billed, totals, failed or stopped jobs and the query cost no job explains. The costliest come first, and meta.isTruncated is true when more matched than the 500 the pages hold. A null cost is not known, not zero. meta.projects says whose jobs could not be read.",
			example:     args{"start_date": exampleStart, "end_date": exampleEnd},
			columns:     []string{"labelValue", "job.jobId", "cost", "slotHours", "tebibytesBilled", "durationMs", "computeIntensity", "jobCount", "job.projectId", "job.location", "job.createdAt"},
			call:        list(h, h.listBigQueryJobs),
		},
		{
			name: "get_bigquery_job", title: "Get BigQuery job", command: "bigquery get-job", summary: "Read one BigQuery job",
			capability:  costnative.APITokenCapabilityViewCosts,
			description: "Read one BigQuery job list_bigquery_jobs names: its cost and, where its connection shows statements, its SQL, the tables it read and what each stage used. live.outcome off means the connection does not show them.",
			example:     args{"project_id": "my-project", "location": "EU", "job_id": "job_..."}, unsmoked: "a workspace need not hold a BigQuery job",
			call: tool(h.getBigQueryJob),
		},
	}
}

type KubernetesEfficiencyInput struct {
	RequiredDates
	GroupBy string `json:"group_by" jsonschema:"the one thing each row is: cluster, namespace, workload, region, nodePool, or label:<key> with a key such as k8s:label:<name> or k8s:node_label:<name>"`
	WorkspaceArg
	FilterArg
}

func (h *handlers) getKubernetesEfficiency(ctx context.Context, in KubernetesEfficiencyInput) (*costnative.KubernetesEfficiency, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	efficiency, err := h.client.GetKubernetesEfficiency(ctx, costnative.GetKubernetesEfficiencyParams{
		WorkspaceID: ws, StartDate: string(in.StartDate), EndDate: string(in.EndDate), GroupBy: slot(in.GroupBy), Filter: in.Filter,
	})
	if err != nil {
		return nil, err
	}
	// The API answers every row in one page, so what does not fit is left out rather than paged.
	rows := efficiency.Rows
	efficiency.Rows = []costnative.KubernetesEfficiencyRow{}
	fits, err := rowsThatFit(h, rows, efficiency)
	if err != nil {
		return nil, err
	}
	efficiency.Rows = orEmpty(rows[:fits])
	efficiency.IsTruncated = efficiency.IsTruncated || fits < len(rows)
	return efficiency, nil
}

type ListBigQueryJobsInput struct {
	RequiredDates
	WorkspaceArg
	GroupBy string                     `json:"group_by,omitempty" jsonschema:"label:<key> for one row per value of that job label, such as label:node_id for dbt's; one row per job when omitted"`
	Sort    costnative.BigQueryJobSort `json:"sort,omitempty" jsonschema:"highest first; cost when omitted, computeIntensity is slot-hours per TiB billed"`
	ListInput
}

// BigQueryJobs are a page of a window's jobs, the costliest first, and what the whole window's come to.
type BigQueryJobs struct {
	Page[costnative.BigQueryJobRow]
	Meta costnative.BigQueryJobPageMeta `json:"meta"`
}

func (h *handlers) listBigQueryJobs(ctx context.Context, in ListBigQueryJobsInput) (BigQueryJobs, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return BigQueryJobs{}, err
	}
	list, err := h.client.ListBigQueryJobs(ctx, costnative.ListBigQueryJobsParams{
		WorkspaceID: ws, StartDate: string(in.StartDate), EndDate: string(in.EndDate), GroupBy: slot(in.GroupBy), Sort: in.Sort,
		Page: pageOrFirst(in.Page), Limit: pageLimit(in.Limit, h.itemsPerPage(longItems), pageSize),
	})
	if err != nil {
		return BigQueryJobs{}, err
	}
	page, err := listed(&list.Page, nil)
	return BigQueryJobs{Page: page, Meta: list.Meta}, err
}

type GetBigQueryJobInput struct {
	ProjectID string `json:"project_id" jsonschema:"the job's project"`
	Location  string `json:"location" jsonschema:"the job's location"`
	JobID     string `json:"job_id" jsonschema:"the job's jobId"`
	WorkspaceArg
}

func (h *handlers) getBigQueryJob(ctx context.Context, in GetBigQueryJobInput) (*costnative.BigQueryJobDetail, error) {
	ws, err := h.workspace(in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return h.client.GetBigQueryJob(ctx, in.JobID, costnative.GetBigQueryJobParams{WorkspaceID: ws, ProjectID: in.ProjectID, Location: in.Location})
}

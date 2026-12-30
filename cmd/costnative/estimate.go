package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/costnative/costnative-cli/internal/costnative"
	"github.com/costnative/costnative-cli/internal/estimate"
	"github.com/costnative/costnative-cli/internal/server"
)

const submitHelp = `Usage: costnative cost-estimate submit [--workspace-id <id>] --repository <owner/name> --pull-request <number>
         --infracost-json <file> [--terraform-plan-json <file>] [--commit <sha>] [--url <https URL>]
         [--infracost-version <version>] [--fail-above <amount>] [--fail-on-outage] [--savings-findings]
         [--output json|table]

Posts a pull request's cost estimate to Costnative from any CI, as the cost estimate Action does in
GitHub Actions and with the Action's own conversion, so both post the same estimate.

It converts Infracost's JSON (Infracost v0.10's infracost diff --format json, or Infracost v2's
infracost diff --json) into the estimate and posts it, which creates the pull request's estimate or
replaces it until the change is applied. With --terraform-plan-json, terraform show -json of the
saved plan, each changed resource carries the ids Costnative measures its cost by. A diff with no
change to a priced resource posts nothing. It prints the estimate as Costnative keeps it: its id,
its status and the planned monthly totals Costnative computed. With --savings-findings it also lists the open
savings findings on the resources the change touches, largest saving first and at most 10, each amount in
the savings finding's own currency. A savings finding is listed only when its resource ID equals one Terraform
knows, which it reads from --terraform-plan-json.

COSTNATIVE_API_TOKEN holds an API token with the Submit cost estimates capability, and View savings
too for --savings-findings; no flag takes it.

Flags:
  --workspace-id <id>            the workspace the estimate belongs to; default: COSTNATIVE_WORKSPACE_ID,
                                 then the token's own, then the default costnative whoami names
  --repository <owner/name>      required: the repository, such as acme/infra
  --pull-request <number>        required: the pull request number
  --infracost-json <file>        required: Infracost's JSON
  --terraform-plan-json <file>   terraform show -json of the saved plan
  --commit <sha>                 the commit the estimate is for
  --url <https URL>              a link to the pull request
  --infracost-version <version>  the Infracost version that wrote the JSON
  --fail-above <amount>          exit 4, after printing the estimate, when the planned monthly change
                                 is above this amount in the estimate's currency; an equal change
                                 passes and a negative one never fails
  --fail-on-outage               exit 1 when Costnative cannot be reached, which is a warning otherwise
  --savings-findings             list the open savings findings on the estimate's resources; savings findings
                                 that cannot be read are a warning, never a failure
  --output <json|table>          JSON unless stdout is a terminal

Exit status: 0 posted, nothing to post, or an outage of Costnative without --fail-on-outage; 1 the
conversion or the request failed; 2 a wrong command line or an input file that cannot be read as
JSON; 3 no access; 4 the planned monthly change is above --fail-above.
`

const applyHelp = `Usage: costnative cost-estimate apply [--workspace-id <id>] --repository <owner/name> --pull-request <number>
         --terraform-plan-json <file> --terraform-state-json <file> [--fail-on-outage] [--output json|table]

Posts the ids the state after the apply gives every resource the plan created or replaced, which
records the pull request's estimate as applied. A resource the state holds no id for is named in a
warning and left out; a pull request with no estimate in the workspace has nothing to apply, which is
no failure.

COSTNATIVE_API_TOKEN holds an API token with the Submit cost estimates capability; no flag takes it.

Flags:
  --workspace-id <id>            the workspace the estimate belongs to; default: COSTNATIVE_WORKSPACE_ID,
                                 then the token's own, then the default costnative whoami names
  --repository <owner/name>      required: the repository, such as acme/infra
  --pull-request <number>        required: the pull request number
  --terraform-plan-json <file>   required: terraform show -json of the plan that was applied
  --terraform-state-json <file>  required: terraform show -json of the state after the apply
  --fail-on-outage               exit 1 when Costnative cannot be reached, which is a warning otherwise
  --output <json|table>          JSON unless stdout is a terminal

Exit status: 0 recorded, nothing to apply, or an outage of Costnative without --fail-on-outage; 1 the
conversion or the request failed; 2 a wrong command line or an input file that cannot be read as
JSON; 3 no access.
`

const (
	estimateSubmit = "submit"
	estimateApply  = "apply"
)

// The flags the commands require, and those the input files come from.
const (
	flagWorkspaceID = "workspace-id"
	flagRepository  = "repository"
	flagPullRequest = "pull-request"
	flagInfracost   = "infracost-json"
	flagPlan        = "terraform-plan-json"
	flagState       = "terraform-state-json"
)

// The savings findings cost-estimate submit --savings-findings lists, the ones the cost estimate Action puts in its
// comment: the queue's To review tab by saving. The API answers no total, so one more than is shown
// is asked for, which tells whether there are more.
const (
	savingsFindingsStage = costnative.SavingsFindingStageToReview
	savingsFindingsSort  = costnative.SavingsFindingSortLargestSaving
	savingsFindingsShown = 10
)

// maxAppliedResources is the most resources one apply takes, the contract's limit.
const maxAppliedResources = 2000

var (
	pullRequestPattern = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
	// A threshold is non-negative: a negative one would fail every pull request that saves nothing.
	failAbovePattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
)

// estimateOptions is a cost-estimate submit or apply command line.
type estimateOptions struct {
	sub                                  string // submit or apply
	workspaceID, repository, pullRequest string
	infracost, plan, state               string
	commit, url, infracostVersion        string
	failAbove                            string
	savingsFindings, failOnOutage        bool
	output                               outputFormat
}

func parseEstimate(sub string, argv []string, output outputFormat) (estimateOptions, error) {
	o := estimateOptions{sub: sub, output: output}
	fs := flag.NewFlagSet(wordEstimate+" "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.workspaceID, flagWorkspaceID, "", "")
	fs.StringVar(&o.repository, flagRepository, "", "")
	fs.StringVar(&o.pullRequest, flagPullRequest, "", "")
	fs.StringVar(&o.plan, flagPlan, "", "")
	fs.BoolVar(&o.failOnOutage, "fail-on-outage", false, "")
	fs.Var(&o.output, "output", "")
	required := []string{flagRepository, flagPullRequest}
	if sub == estimateSubmit {
		fs.StringVar(&o.infracost, flagInfracost, "", "")
		fs.StringVar(&o.commit, "commit", "", "")
		fs.StringVar(&o.url, "url", "", "")
		fs.StringVar(&o.infracostVersion, "infracost-version", "", "")
		fs.StringVar(&o.failAbove, "fail-above", "", "")
		fs.BoolVar(&o.savingsFindings, "savings-findings", false, "")
		required = append(required, flagInfracost)
	} else {
		fs.StringVar(&o.state, flagState, "", "")
		required = append(required, flagPlan, flagState)
	}
	if err := fs.Parse(argv); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return o, errHelp
		}
		return o, &usageError{msg: unprefixed(err)}
	}
	if fs.NArg() > 0 {
		return o, usagef("unexpected argument %q: every argument is a --flag", fs.Arg(0))
	}
	// A pipeline that passes a variable nobody set names no workspace, which is a mistake and not a wish
	// for the default.
	fs.Visit(func(given *flag.Flag) {
		if given.Name == flagWorkspaceID {
			required = append([]string{flagWorkspaceID}, required...)
		}
	})
	var missing []string
	for _, name := range required {
		if strings.TrimSpace(fs.Lookup(name).Value.String()) == "" {
			missing = append(missing, "--"+name)
		}
	}
	if len(missing) > 0 {
		return o, usagef("missing %s", strings.Join(missing, ", "))
	}
	if n, err := strconv.ParseInt(o.pullRequest, 10, 64); !pullRequestPattern.MatchString(o.pullRequest) || err != nil || n > math.MaxInt32 {
		return o, usagef("--pull-request takes a pull request number, not %q", o.pullRequest)
	}
	if o.url != "" && !strings.HasPrefix(o.url, "https://") {
		return o, usagef("--url must start with https://")
	}
	if o.failAbove != "" && !failAbovePattern.MatchString(o.failAbove) {
		return o, usagef("--fail-above takes a non-negative amount such as 500 or 99.50, not %q", o.failAbove)
	}
	return o, nil
}

// estimate runs cost-estimate submit or cost-estimate apply. Neither marks its request as an agent's: a CI
// job is no agent, and the setting that refuses agents' writes must never refuse it.
func (c *cli) estimate(ctx context.Context, sub string, argv []string, output outputFormat) int {
	o, err := parseEstimate(sub, argv, output)
	if errors.Is(err, errHelp) {
		return c.help(nil, []string{wordEstimate, sub})
	}
	if err != nil {
		return c.fail(exitUsage, err.Error()+"; costnative cost-estimate "+sub+" --help lists its flags")
	}
	client, code := c.client(ctx)
	if code != exitOK {
		return code
	}
	// Before any request: a file that cannot be read is a wrong command line, also while the API does not answer.
	documents, code := c.estimateDocuments(o)
	if code != exitOK {
		return code
	}
	if o.workspaceID == "" {
		// Without one the run is over, after an outage too, whose exit status is 0.
		if o.workspaceID, code = c.estimateWorkspace(ctx, client, o); o.workspaceID == "" {
			return code
		}
	}
	if sub == estimateSubmit {
		return c.submitEstimate(ctx, client, o, documents)
	}
	return c.applyEstimate(ctx, client, o, documents)
}

// estimateDocuments are the JSON files a command line names, nil for a flag it leaves out.
type estimateDocuments struct{ infracost, plan, state map[string]any }

func (c *cli) estimateDocuments(o estimateOptions) (estimateDocuments, int) {
	var documents estimateDocuments
	for _, file := range []struct {
		flagName, path string
		into           *map[string]any
	}{
		{flagInfracost, o.infracost, &documents.infracost}, {flagPlan, o.plan, &documents.plan}, {flagState, o.state, &documents.state},
	} {
		if file.path == "" {
			continue
		}
		doc, code := c.document(file.flagName, file.path)
		if code != exitOK {
			return estimateDocuments{}, code
		}
		*file.into = doc
	}
	return documents, exitOK
}

// document reads the JSON object a flag names; on failure it returns the exit status the failure
// has been reported with.
func (c *cli) document(flagName, path string) (map[string]any, int) {
	data, err := os.ReadFile(path) //nolint:gosec // reading the file the user named is the command's job
	if err != nil {
		return nil, c.fail(exitUsage, fmt.Sprintf("--%s: %v", flagName, err))
	}
	doc, err := estimate.Decode(data)
	if err != nil {
		return nil, c.fail(exitUsage, fmt.Sprintf("--%s (%s) is %v", flagName, path, err))
	}
	return doc, exitOK
}

// decodeBody reads a program's output into the SDK's request, refusing a member the request does
// not carry, so a program that grows one fails here rather than posting without it.
func decodeBody(raw []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("the converted document does not fit the request: %w", err)
	}
	return nil
}

func (c *cli) submitEstimate(ctx context.Context, client *costnative.Client, o estimateOptions, documents estimateDocuments) int {
	raw, err := estimate.Estimate(documents.infracost, documents.plan, estimate.Args{
		WorkspaceID: o.workspaceID, Repository: o.repository, PullRequest: o.pullRequest,
		Commit: o.commit, URL: o.url, SourceVersion: o.infracostVersion,
	})
	if err != nil {
		return c.fail(exitFailed, err.Error())
	}
	var input costnative.SubmitCostEstimateRequest
	if err := decodeBody(raw, &input); err != nil {
		return c.fail(exitFailed, err.Error())
	}
	if len(input.Resources) == 0 {
		c.note(fmt.Sprintf("No resource's cost changes in %s: nothing to post.", o.infracost))
		return exitOK
	}
	posted, err := client.SubmitCostEstimate(ctx, input)
	if err != nil {
		return c.requestFailed(ctx, o, err)
	}
	outcome := "updated"
	if posted.UpdatedAt == nil {
		outcome = "created"
	}
	c.note(fmt.Sprintf("Posted the cost estimate %s for %s#%s: %d resources, %s.",
		posted.ID, o.repository, o.pullRequest, len(input.Resources), outcome))
	result := submitResult{CostEstimate: posted}
	if o.savingsFindings {
		result.SavingsFindings = c.openSavingsFindings(ctx, client, o, posted.ID, input.Resources)
	}
	if code := c.printEstimate(result, o.output); code != exitOK {
		return code
	}
	if o.failAbove == "" {
		return exitOK
	}
	return c.judge(posted, o.failAbove)
}

// submitResult is what cost-estimate submit prints. SavingsFindings is a list, empty when no savings finding is open, and
// nil, which prints nothing, without --savings-findings or when the savings findings could not be read.
type submitResult struct {
	*costnative.CostEstimate
	SavingsFindings any `json:"savingsFindings,omitempty"`
}

// savingsFindingRow is a savings finding in the table, which has no room for its evidence and history. Its id comes
// first: the title is the provider's text, and GitHub Actions runs a log line that starts with :: as a command.
type savingsFindingRow struct {
	ID                     string             `json:"id"`
	Title                  string             `json:"title"`
	ResourceID             *string            `json:"resourceId"`
	EstimatedMonthlySaving costnative.Decimal `json:"estimatedMonthlySaving"`
	Currency               string             `json:"currency"`
}

// openSavingsFindings reads the open savings findings on the resources of the estimate posted as id: as
// savings-finding list prints them for JSON, and as rows for a table. The estimate is posted by now, so
// a failure is a warning and the command goes on.
func (c *cli) openSavingsFindings(ctx context.Context, client *costnative.Client, o estimateOptions, id string, resources []costnative.CostEstimateResourceRequest) any {
	if id == "" {
		// The client drops an empty filter, and the answer would be the whole workspace's savings findings.
		c.note("warning: the open savings findings are not listed: Costnative answered without the estimate's id")
		return nil
	}
	list, err := client.ListSavingsFindings(ctx, costnative.ListSavingsFindingsParams{
		WorkspaceID: o.workspaceID, Stages: []costnative.SavingsFindingStage{savingsFindingsStage}, CostEstimateID: id, Sort: savingsFindingsSort, Limit: savingsFindingsShown + 1,
	})
	if apiErr := (*costnative.CostnativeError)(nil); costnative.IsMissingCapability(err) && errors.As(err, &apiErr) {
		c.note(fmt.Sprintf("warning: the open savings findings are not listed: the token lacks the %s capability, View savings in the console (%s)",
			costnative.APITokenCapabilityViewSavingsFindings, apiErr.Message()))
		return nil
	}
	if err != nil {
		c.note("warning: the open savings findings are not listed: " + server.ToolError(err).Error())
		return nil
	}
	withID := 0
	for _, r := range resources {
		if r.ResourceIDs != nil && len(*r.ResourceIDs) > 0 {
			withID++
		}
	}
	// A resource without an ID cannot be checked, and an empty list alone would read as no waste.
	c.note(fmt.Sprintf("Checked %d of %d resources against the open savings findings, by resource ID.", withID, len(resources)))
	if o.plan == "" {
		c.note("warning: without --terraform-plan-json no resource carries an ID a savings finding can match")
	}
	shown := list.Data[:min(len(list.Data), savingsFindingsShown)]
	if len(list.Data) > savingsFindingsShown {
		c.note("More savings findings are open on these resources: open Savings in Costnative for all of them.")
	}
	if o.output != outputTable {
		return append([]costnative.SavingsFinding{}, shown...)
	}
	rows := make([]savingsFindingRow, 0, len(shown))
	for _, f := range shown {
		rows = append(rows, savingsFindingRow{ID: f.ID, Title: f.Title, ResourceID: f.ResourceID, EstimatedMonthlySaving: f.EstimatedMonthlySaving,
			Currency: f.Currency})
	}
	return rows
}

// judge compares the planned monthly change with --fail-above as exact decimals: a float rounds
// amounts with more than 15 or so significant digits, and the API's carry 8 decimal places beside
// any number of whole ones.
func (c *cli) judge(posted *costnative.CostEstimate, failAbove string) int {
	change, err := posted.Planned.MonthlyChange.Rat()
	if err != nil {
		// Failing here would fail every pull request until the API answers with totals, so the gate is
		// left open, loudly.
		c.note("warning: --fail-above is not applied: Costnative answered without the planned totals, so the change cannot be judged")
		return exitOK
	}
	currency := posted.Currency
	// failAbovePattern admits only what SetString parses.
	limit, _ := new(big.Rat).SetString(failAbove)
	planned := posted.Planned.MonthlyChange.String()
	if change.Cmp(limit) > 0 {
		return c.fail(exitThreshold, fmt.Sprintf("the planned monthly change, %s %s, is above --fail-above, %s %s", planned, currency, failAbove, currency))
	}
	c.note(fmt.Sprintf("The planned monthly change, %s %s, is not above --fail-above, %s %s.", planned, currency, failAbove, currency))
	return exitOK
}

func (c *cli) applyEstimate(ctx context.Context, client *costnative.Client, o estimateOptions, documents estimateDocuments) int {
	// parseEstimate admits only a number that fits.
	pullRequest, _ := strconv.Atoi(o.pullRequest)
	applied, err := estimate.Apply(documents.plan, documents.state, o.workspaceID, o.repository, pullRequest)
	switch {
	case errors.Is(err, estimate.ErrNotAPlan):
		return c.fail(exitFailed, fmt.Sprintf("--%s (%s) is %v", flagPlan, o.plan, err))
	case errors.Is(err, estimate.ErrNotAState):
		return c.fail(exitFailed, fmt.Sprintf("--%s (%s) is %v", flagState, o.state, err))
	case err != nil:
		return c.fail(exitFailed, err.Error())
	}
	for _, address := range applied.Missing {
		c.note(fmt.Sprintf("warning: %s is created or replaced by the plan, but the state holds no id for it; it is left out", address))
	}
	var input costnative.ApplyCostEstimateRequest
	if err := decodeBody(applied.Body, &input); err != nil {
		return c.fail(exitFailed, err.Error())
	}
	resources := 0
	if input.Resources != nil {
		resources = len(*input.Resources)
	}
	if resources > maxAppliedResources {
		return c.fail(exitFailed, fmt.Sprintf("the plan creates or replaces %d resources with ids, more than the %d one apply takes",
			resources, maxAppliedResources))
	}
	recorded, err := client.ApplyCostEstimate(ctx, input)
	if apiErr := (*costnative.CostnativeError)(nil); costnative.IsNotFound(err) && errors.As(err, &apiErr) {
		// A pull request whose plan changed no priced resource posted no estimate, so this is no
		// failure. The API's reason is printed: a mistyped workspace answers 404 too.
		c.note(fmt.Sprintf("No cost estimate for %s#%s in this workspace: nothing to apply (%s).", o.repository, o.pullRequest, apiErr.Message()))
		return exitOK
	}
	if err != nil {
		return c.requestFailed(ctx, o, err)
	}
	c.note(fmt.Sprintf("Recorded the apply of the cost estimate %s for %s#%s: %d created or replaced resources with ids.",
		recorded.ID, o.repository, o.pullRequest, resources))
	return c.printEstimate(recorded, o.output)
}

// firstServerError is the lowest 5xx status. net/http has a constant for it, but the commands may not
// import that package, so that every call to the Public API goes through the SDK copy.
const firstServerError = 500

// isOutage reports whether err is Costnative out of reach, a 429, a 5xx or no answer at all once the
// retries are spent, and not a refusal or a certificate, which the job's owner can repair.
func isOutage(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	if apiErr := (*costnative.CostnativeError)(nil); errors.As(err, &apiErr) {
		return costnative.IsRateLimited(err) || apiErr.Status >= firstServerError
	}
	if untrusted := (*tls.CertificateVerificationError)(nil); errors.As(err, &untrusted) {
		return false
	}
	var noAnswer net.Error
	return errors.As(err, &noAnswer)
}

// requestFailed ends a run whose request failed. An outage of Costnative does not fail the job unless
// --fail-on-outage asks for it: the job is often a required check of every pull request, and after an apply
// the infrastructure is already changed.
func (c *cli) requestFailed(ctx context.Context, o estimateOptions, err error) int {
	if o.failOnOutage || !isOutage(ctx, err) {
		return c.failure(server.ToolError(err).Error())
	}
	undone := "the apply was not recorded"
	if o.sub == estimateSubmit {
		undone = "the estimate was not posted"
		if o.failAbove != "" {
			undone += " and --fail-above was not applied"
		}
	}
	c.note("warning: Costnative could not be reached, so " + undone + ": " + server.ToolError(err).Error())
	return exitOK
}

// printEstimate prints an estimate, or an estimate with its savings findings, in output's form.
func (c *cli) printEstimate(result any, output outputFormat) int {
	raw, err := json.Marshal(result)
	if err != nil {
		return c.fail(exitFailed, err.Error())
	}
	return c.writeResult(raw, output)
}

// note writes one line to stderr, beside the result on stdout. Its values come from the pull
// request and the API, so it is escaped as an error is.
func (c *cli) note(msg string) {
	c.warn(escape(msg) + "\n")
}

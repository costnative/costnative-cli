package server

import (
	"maps"
	"net/http"
	"slices"
	"testing"
)

const (
	listHoldsIt    = "its list carries the whole object"
	membersOnly    = "members are not an assistant's to read"
	accessList     = "an access list names members, which are not an assistant's to read"
	convertedMoney = "amounts arrive converted, with their conversion named"
	setupQuestion  = "a setup and support question the docs tools answer"
	uploadRecord   = "the uploading pipeline's own record"
	consoleSetting = "a console setting; list_savings_findings answers what a rule declined and why"
)

// readsWithoutATool are the reads no tool calls, each with why. A read the contract gains fails
// TestEveryPublicReadHasAToolOrAReason until a tool calls it or it is listed here.
var readsWithoutATool = map[string]string{
	"GetCostAdjustment": listHoldsIt, "GetEvent": listHoldsIt, "GetFolder": listHoldsIt, "GetTagKey": listHoldsIt, "GetWorkspaceConnection": listHoldsIt,
	"GetNotificationChannel": "its list carries the object, without its settings",

	"ListUsers": membersOnly, "GetUser": membersOnly, "GetTeam": membersOnly, "ListTeamMembers": membersOnly, "GetTeamMember": membersOnly,
	"GetCostAlertAccess": accessList, "GetCostReportAccess": accessList, "GetDashboardAccess": accessList, "GetFolderAccess": accessList,

	"GetExchangeRate": convertedMoney, "GetExchangeRatePolicy": convertedMoney, "ListCurrencies": convertedMoney, "ListExchangeRates": convertedMoney,
	"GetProviderTrustIdentity": setupQuestion, "GetDataProcessingAgreement": setupQuestion, "ListConnectionSyncs": setupQuestion, "ListProviders": setupQuestion,
	"GetSavingsDeclineRule": consoleSetting, "ListSavingsDeclineRules": consoleSetting,
	"GetSavingsView":        "a console layout; search_saved_objects answers its ID, which is what a widget takes",
	"ListCustomCostUploads": uploadRecord, "GetCustomCostUpload": uploadRecord,

	"ListDashboardVersions":          "a dashboard's history, which the console restores",
	"ListBudgetVersions":             "a budget's history, which the console activates",
	"GetBudgetVersion":               "a budget's history, which the console activates",
	"GetKubernetesEfficiencyHistory": "a chart's series; get_kubernetes_efficiency answers a window, and a narrower window answers a bin",
	"ListEvents":                     "a webhook consumer's feed; each object's own list answers what changed",
	"ListAuditLogs":                  "a record of people for people, which the console reads",
	"GetTeamWorkspaceAccess":         "set_team_default_dashboard looks through the list, since it may not know the workspace",
	"ListTeamWorkspaceAccess":        "set_team_default_dashboard alone reads it, to find the default it takes away",
	"Ping":                           "a health check",
}

// Every read of the Public API is a tool's, or says here why it is none.
func TestEveryPublicReadHasAToolOrAReason(t *testing.T) {
	api := newAPI(t)
	callsOf(t, api, session(t, api), everyTool(t))
	called := map[string]bool{getMe: true}
	for _, r := range api.Requests() {
		called[r.Operation] = true
	}
	for id, op := range api.Operations() {
		_, excused := readsWithoutATool[id]
		switch {
		case op.Method != http.MethodGet || called[id] == !excused:
		case excused:
			t.Errorf("a tool calls %s, which readsWithoutATool says none does", id)
		default:
			t.Errorf("no tool calls %s (%s): add one, or say why in readsWithoutATool", id, op.Path)
		}
	}
	for id := range readsWithoutATool {
		if _, ok := api.Operations()[id]; !ok {
			t.Errorf("readsWithoutATool names %s, which the contract does not have", id)
		}
	}
}

const getMe = "GetMe"

// A tool is an organization token's alone exactly when an operation it calls is: a workspace token is
// refused there whatever it carries, so the tool must not be served to it.
func TestOrganizationToolsAreTheContractsOrganizationOperations(t *testing.T) {
	api := newAPI(t)
	cs := session(t, api)
	operations := api.Operations()
	marked := 0
	for _, entry := range Catalog() {
		if entry.Capability == NoCapability {
			continue
		}
		before := len(api.Requests())
		calls(t, cs, entry.Name, ownCall(t, entry))
		organization := map[string]bool{}
		for _, r := range api.Requests()[before:] {
			if operations[r.Operation].Organization {
				organization[r.Operation] = true
			}
		}
		if entry.Organization != (len(organization) > 0) {
			t.Errorf("%s is an organization token's tool: %t, yet its call reaches the organization operations %v",
				entry.Name, entry.Organization, slices.Sorted(maps.Keys(organization)))
		}
		if entry.Organization {
			marked++
		}
	}
	if marked == 0 {
		t.Error("no tool is an organization token's alone, yet list_teams calls ListTeams")
	}
}

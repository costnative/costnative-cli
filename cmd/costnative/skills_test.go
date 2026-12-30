package main

import (
	"net/http"
	"strings"
	"testing"
)

// The skills command reads the copy built into the binary: no token, and no request anywhere.
func TestSkillReadNeedsNoToken(t *testing.T) {
	portal, requests := docsPortal(t, http.StatusOK)
	res := invokeDocs(t, portal, map[string]string{}, "skill", "read", "--skill", "cost-recipes", "--file", "references/weekly-services-pulse.md")
	if res.code != exitOK || !strings.Contains(res.stdout, "## Confirm before") {
		t.Fatalf("skill read: exit %d, %.200s %s", res.code, res.stdout, res.stderr)
	}
	res = invokeDocs(t, portal, map[string]string{}, "skill", "read", "--skill", "cost-recipes", "--file", "../check-budget/SKILL.md")
	if res.code == exitOK {
		t.Errorf("skill read answered a file outside the skill: %.200s", res.stdout)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("skill read made %d requests", n)
	}
}

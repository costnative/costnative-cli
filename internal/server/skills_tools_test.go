package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/costnative"
	"github.com/costnative/costnative-cli/internal/skills"
)

var skillsTools = []string{"get_skill"}

// ungatedTools are the tools that need no capability, in registration order.
func ungatedTools() []string {
	return slices.Concat(docsTools, skillsTools)
}

// maxSkillTreeBytes bounds what the skills add to the binary and to an assistant that reads them
// all; a skill or card that pushes past it is too long for one read.
const maxSkillTreeBytes = 256 << 10

func skillsSession(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv, err := Build(nil, meOf(false, costnative.APITokenCapabilityViewBudgets), Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return connected(t, srv)
}

// get_skill names every skill in its argument's own schema, so no second tool lists them.
func TestGetSkillNamesAndReadsEverySkill(t *testing.T) {
	cs := skillsSession(t)
	want, err := skills.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(want) == 0 {
		t.Fatal("the package holds no skill")
	}
	named := properties(t, everyTool(t)["get_skill"])["skill"]
	for _, s := range want {
		if !slices.Contains(named.Enum, any(s.Name)) || !strings.Contains(named.Description, s.Name+": ") {
			t.Errorf("get_skill's argument does not say what %s is for", s.Name)
		}
		got := answered[GetSkillResult](t, calls(t, cs, "get_skill", map[string]any{"skill": s.Name}))
		if got.Writes != s.Writes || !slices.Equal(got.Files, s.Files) {
			t.Errorf("get_skill %s: writes %v, files %v; the package has %v, %v", s.Name, got.Writes, got.Files, s.Writes, s.Files)
		}
	}
	if len(named.Enum) != len(want) {
		t.Errorf("get_skill names %d skills, the package holds %d", len(named.Enum), len(want))
	}

	res := calls(t, cs, "get_skill", map[string]any{"skill": "check-budget"})
	main := answered[GetSkillResult](t, res)
	if main.File != skills.Main || !strings.HasPrefix(main.Content, "---\nname: check-budget\n") {
		t.Errorf("get_skill without a file read %s: %.60q", main.File, main.Content)
	}
	res = calls(t, cs, "get_skill", map[string]any{"skill": "cost-recipes", "file": "references/weekly-services-pulse.md"})
	card := answered[GetSkillResult](t, res)
	if !strings.Contains(card.Content, "## Confirm before") {
		t.Errorf("get_skill read the card as %.80q", card.Content)
	}
}

func TestGetSkillReadsOnlyTheEmbeddedTree(t *testing.T) {
	cs := skillsSession(t)
	for _, args := range []map[string]any{
		{"skill": "no-such-skill"},
		{"skill": "../server"},
		{"skill": "check-budget", "file": "../cost-recipes/SKILL.md"},
		{"skill": "check-budget", "file": "/etc/passwd"},
		{"skill": "check-budget", "file": "../../skills.go"},
		{"skill": "cost-recipes", "file": "references/../../check-budget/SKILL.md"},
		{"skill": "check-budget", "file": "references\\..\\SKILL.md"},
		{"skill": "check-budget", "file": "references/weekly-services-pulse.md"},
		{"skill": "check-budget", "file": "https://example.test/SKILL.md"},
	} {
		res := calls(t, cs, "get_skill", args)
		if !res.IsError {
			t.Errorf("get_skill %v succeeded: %.80s", args, textOf(res))
			continue
		}
		says := func(advice string) bool { return strings.Contains(textOf(res), advice) }
		if !says("check-budget") && !says("without ..") && !says("SKILL.md is answered with the files it has") {
			t.Errorf("get_skill %v refused without saying what to do: %s", args, textOf(res))
		}
	}
}

// Each skill file fits the bound that keeps an answer within an assistant's tool result.
func TestSkillFilesFitOneResult(t *testing.T) {
	list, err := skills.List()
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, s := range list {
		for _, file := range s.Files {
			content, err := skills.Read(s.Name, file)
			if err != nil {
				t.Fatal(err)
			}
			total += len(content)
			encoded, err := json.Marshal(GetSkillResult{Skill: s.Name, File: file, Content: content})
			if err != nil {
				t.Fatal(err)
			}
			if len(encoded) > maxResultChars {
				t.Errorf("%s/%s answers %d bytes, more than %d", s.Name, file, len(encoded), maxResultChars)
			}
		}
	}
	if total > maxSkillTreeBytes {
		t.Errorf("the skills hold %d bytes, more than %d", total, maxSkillTreeBytes)
	}
}

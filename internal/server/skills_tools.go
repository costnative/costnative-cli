package server

import (
	"context"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/costnative/costnative-cli/internal/skills"
)

// skillsText ends a skills tool's description with what it reads and what it sends.
func skillsText(description string) string {
	return description + " Needs no capability: it reads the skills built into this server and sends nothing anywhere."
}

// SkillName is one of the skills the server carries. Its schema lists them, each with its line, so an
// assistant picks one without another call.
type SkillName string

// carried is every skill the server carries, read from the binary once.
var carried = sync.OnceValue(func() []skills.Skill {
	list, err := skills.List()
	if err != nil {
		panic(err) // a program error: the skills are part of the binary
	}
	return list
})

func skillNameSchema() *jsonschema.Schema {
	s := &jsonschema.Schema{Type: "string"}
	lines := make([]string, 0, len(carried()))
	for _, skill := range carried() {
		s.Enum = append(s.Enum, skill.Name)
		line, _, _ := strings.Cut(skill.Description, ". ")
		lines = append(lines, skill.Name+": "+strings.TrimSuffix(line, "."))
	}
	s.Description = strings.Join(lines, "; ")
	return s
}

// GetSkillInput names a skill and one of its files.
type GetSkillInput struct {
	Skill SkillName `json:"skill"`
	File  string    `json:"file,omitempty" jsonschema:"one of the skill's files the answer lists, such as references/weekly-services-pulse.md; its SKILL.md when omitted"`
}

// GetSkillResult is one file of a skill.
type GetSkillResult struct {
	Skill   string   `json:"skill"`
	File    string   `json:"file"`
	Writes  bool     `json:"writes,omitempty"` // the skill saves something after the user agrees
	Files   []string `json:"files"`
	Content string   `json:"content"`
}

func (h *handlers) getSkill(_ context.Context, in GetSkillInput) (GetSkillResult, error) {
	file := in.File
	if file == "" {
		file = skills.Main
	}
	content, err := skills.Read(string(in.Skill), file)
	if err != nil {
		return GetSkillResult{}, refusal(err.Error()) // the binary holds the skills, so nothing was asked
	}
	out := GetSkillResult{Skill: string(in.Skill), File: file, Content: content}
	for _, skill := range carried() {
		if skill.Name == out.Skill {
			out.Files, out.Writes = skill.Files, skill.Writes
		}
	}
	return out, nil
}

// skillsTools are the tools over the agent skills.
func (h *handlers) skillsTools() []toolDef {
	return []toolDef{
		{
			name: "get_skill", title: "Read an agent skill", command: "skill read", summary: "Read a Costnative agent skill",
			capability: NoCapability, ends: skillsText,
			description: "Read a Costnative agent skill as markdown: a step-by-step guide for a cost job, such as investigating a cost change, checking budgets, a monthly review or building a report or dashboard, and a library of ready jobs. skill lists them with what each does. Read the one that fits a job before starting it, and follow it. files names its files, such as a job's card, and writes says that it saves something after the user agrees. Reads only the skills' own files.",
			example:     args{"skill": "cost-recipes", "file": "references/weekly-services-pulse.md"},
			call:        tool(h.getSkill),
		},
	}
}

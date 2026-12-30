package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/costnative/costnative-cli/internal/server"
)

var (
	update         = flag.Bool("update", false, "rewrite the golden files")
	acceptBreaking = flag.Bool("accept-breaking", false, "let -update write commands that lost a name or a flag")
)

// helpFlag is a flag a help text lists, at the start of its line.
var helpFlag = regexp.MustCompile(`(?m)^ +--([a-z][a-z-]*)`)

func everyCommand(t *testing.T) []*command {
	t.Helper()
	commands, err := loadCommands()
	if err != nil {
		t.Fatal(err)
	}
	return commands
}

// A command and its flags stand in scripts and in CI, so each is pinned: a name that changes or goes
// shows here first. The checks of the agent skills and of the docs, which have no Go toolchain, read the commands from it.
func TestCommandsAreTheGolden(t *testing.T) {
	type entry struct {
		Name   string   `json:"name"`
		Tool   string   `json:"tool,omitempty"`
		Writes bool     `json:"writes,omitempty"`
		Flags  []string `json:"flags,omitempty"`
	}
	var entries []entry
	for _, own := range ownCommands {
		flags := helpFlag.FindAllStringSubmatch(own.help, -1)
		e := entry{Name: own.name, Writes: strings.HasPrefix(own.name, wordEstimate+" ")}
		for _, match := range flags {
			if !slices.Contains(e.Flags, match[1]) {
				e.Flags = append(e.Flags, match[1])
			}
		}
		slices.Sort(e.Flags)
		entries = append(entries, e)
	}
	entries = append(entries, entry{Name: wordHelp}, entry{Name: wordVersion})
	for _, cmd := range everyCommand(t) {
		e := entry{Name: cmd.name, Tool: cmd.tool.Name, Writes: cmd.writes}
		for _, p := range cmd.params {
			e.Flags = append(e.Flags, p.flag)
		}
		e.Flags = append(e.Flags, "output")
		entries = append(entries, e)
	}
	got, err := json.MarshalIndent(map[string]any{"commands": entries}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	const path = "testdata/commands.json"
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var pinned struct {
		Commands []entry `json:"commands"`
	}
	if err := json.Unmarshal(want, &pinned); err != nil {
		t.Fatal(err)
	}
	for _, was := range pinned.Commands {
		i := slices.IndexFunc(entries, func(e entry) bool { return e.Name == was.Name })
		if i < 0 {
			if !*acceptBreaking {
				t.Fatalf("scripts run %q, which is gone; keep it, or accept the break with -accept-breaking", was.Name)
			}
			continue
		}
		for _, name := range was.Flags {
			if !slices.Contains(entries[i].Flags, name) && !*acceptBreaking {
				t.Fatalf("scripts pass --%s to %q, which no longer takes it; keep it, or accept the break with -accept-breaking", name, was.Name)
			}
		}
	}
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
		want = got
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs; a command or flag that went breaks the scripts that name it. Review it, then rerun with -run IsTheGolden|AreTheGolden -update:\n%s", path, got)
	}
}

func TestEveryToolIsOneCommand(t *testing.T) {
	commands := everyCommand(t)
	tools := map[string]string{}
	for _, cmd := range commands {
		if other, taken := tools[cmd.name]; taken {
			t.Errorf("%s runs %s and %s", cmd.name, other, cmd.tool.Name)
		}
		tools[cmd.name] = cmd.tool.Name
		for _, own := range ownCommands {
			if own.name == cmd.name || own.name == cmd.noun() {
				t.Errorf("%s hides the command %s", own.name, cmd.name)
			}
		}
	}
	if len(tools) != len(server.Catalog()) {
		t.Errorf("%d commands run a tool, the catalog holds %d tools", len(tools), len(server.Catalog()))
	}
}

// Help is written for a person: a tool and an argument it names stand there as a command and a flag,
// and the sentences that instruct an assistant do not.
func TestHelpSpeaksOfCommands(t *testing.T) {
	commands := everyCommand(t)
	word := regexp.MustCompile(`\b[a-z]+(_[a-z]+)+\b`)
	tools := map[string]bool{}
	for _, cmd := range commands {
		tools[cmd.tool.Name] = true
	}
	for _, cmd := range commands {
		help := commandHelp(cmd, commands)
		for _, named := range word.FindAllString(help, -1) {
			if tools[named] || slices.ContainsFunc(cmd.params, func(p param) bool { return p.name == named }) {
				t.Errorf("costnative %s --help names %s as an assistant would", cmd.name, named)
			}
		}
		if strings.Contains(help, "Call it only for a change the user asked for") {
			t.Errorf("costnative %s --help instructs an assistant", cmd.name)
		}
	}
}

func TestUsageNamesEveryCommand(t *testing.T) {
	commands := everyCommand(t)
	usage := usageText(commands)
	for _, cmd := range commands {
		if !strings.Contains(usage, cmd.noun()) || !strings.Contains(nounHelp(commands, cmd.noun())+usage, cmd.summary) {
			t.Errorf("the help names no %s", cmd.name)
		}
	}
	for _, own := range ownCommands {
		if own.help == "" || !strings.HasPrefix(own.help, "Usage: costnative "+strings.Fields(own.name)[0]) {
			t.Errorf("%s has no help of its own", own.name)
		}
	}
}

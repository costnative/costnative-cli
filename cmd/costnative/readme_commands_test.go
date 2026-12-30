package main

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	readmeShell   = regexp.MustCompile("(?ms)^```bash\n(.*?)^```$")
	readmeCommand = regexp.MustCompile(`(?m)^costnative ([^|\n]+)`)
	readmeFlag    = regexp.MustCompile(`--([a-z][a-z-]*)`)
)

// A reader copies the README's commands before any other, so each names a command the program has and
// flags that command takes. commands.json is the golden list of both, but for --help, which every command takes.
func TestTheReadmesCommandsExist(t *testing.T) {
	readme, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatal(err)
	}
	golden, err := os.ReadFile("testdata/commands.json")
	if err != nil {
		t.Fatal(err)
	}
	var known struct {
		Commands []struct {
			Name  string   `json:"name"`
			Flags []string `json:"flags"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(golden, &known); err != nil {
		t.Fatal(err)
	}
	takes := map[string][]string{}
	for _, command := range known.Commands {
		takes[command.Name] = append(command.Flags, "help")
	}
	ran := map[string]bool{}
	for _, block := range readmeShell.FindAllStringSubmatch(string(readme), -1) {
		for _, line := range readmeCommand.FindAllStringSubmatch(strings.ReplaceAll(block[1], "\\\n", " "), -1) {
			name, _, _ := strings.Cut(line[1], "--")
			name = strings.TrimSpace(name)
			flags, exists := takes[name]
			if !exists {
				t.Errorf("the README runs `costnative %s`, which is no command", name)
				continue
			}
			ran[name] = true
			for _, flag := range readmeFlag.FindAllStringSubmatch(line[1], -1) {
				if !slices.Contains(flags, flag[1]) {
					t.Errorf("the README passes --%s to `costnative %s`, which does not take it", flag[1], name)
				}
			}
		}
	}
	for _, first := range []string{"login", "cost get-summary"} {
		if !ran[first] {
			t.Errorf("the README's first calls run no `costnative %s`", first)
		}
	}
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/costnative/costnative-cli/internal/apitest"
	"github.com/costnative/costnative-cli/internal/server"
)

// smokeCommandTimeout bounds one command, so a hung one fails under its own name. Only a command
// is bounded: the smoke runs every read command as its own race-built process, about five
// seconds each on a loaded gate machine, so a budget for the whole run shrinks with every command
// the catalog gains until it kills a healthy run part way; go test's -timeout bounds the run.
const smokeCommandTimeout = 3 * time.Minute

// TestCLISmokeAgainstADeployedAPI runs the CLI smoke against a deployed Public API, with the token of
// the server's smoke.
func TestCLISmokeAgainstADeployedAPI(t *testing.T) {
	token := os.Getenv(smokeTokenEnv)
	if token == "" {
		t.Skip(smokeTokenEnv + " is not set")
	}
	smokeCLI(t, token, smokeBase(), os.Getenv(smokeDocsEnv) != "skip")
}

// TestCLISmokeAgainstTheFakeAPI runs the CLI smoke with a Read only token against the fake API, so a
// command the smoke cannot call with that token fails here, not first against a deployed API.
func TestCLISmokeAgainstTheFakeAPI(t *testing.T) {
	// Each run starts the CLI as a process per command, so the two run side by side and beside the
	// package's other long tests, which keeps the race run inside its timeout.
	t.Parallel()
	for name, agentWrites := range map[string]bool{"agent writes off": false, "agent writes on": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := apitest.New(t, contractPath, apitest.Token{Secret: tokenSecret, Capabilities: names(readOnlyPreset())})
			api.SetAgentWrites(agentWrites)
			smokeCLI(t, tokenSecret, api.URL(), false)
		})
	}
}

// smokeCLI runs the CLI as a process against the Public API at baseURL: whoami, then every read
// command once, each of which must exit 0 with JSON on stdout. The token is a Read only token, so
// the write commands are left out. It fails when report list names no report, which would
// leave report data uncalled.
func smokeCLI(t *testing.T, token, baseURL string, docs bool) {
	t.Helper()
	env := append(withoutCostnative(os.Environ()), mainEnv+"=1", "COSTNATIVE_API_TOKEN="+token, "COSTNATIVE_BASE_URL="+baseURL)

	cliRun := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), smokeCommandTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], args...)
		cmd.Env = env
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("costnative %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
		}
		if strings.Contains(stdout.String()+stderr.String(), token) {
			t.Fatalf("costnative %s printed the token", strings.Join(args, " "))
		}
		if !json.Valid(stdout.Bytes()) {
			t.Fatalf("costnative %s printed no JSON:\n%s", strings.Join(args, " "), stdout.String())
		}
		t.Logf("costnative %s: ok", strings.Join(args[:min(2, len(args))], " "))
		return stdout.String()
	}

	var me struct {
		WorkspaceID *string `json:"workspaceId"`
	}
	if err := json.Unmarshal([]byte(cliRun("whoami")), &me); err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(cliRun("workspace", "list")), &listed); err != nil || len(listed.Items) == 0 {
		t.Fatalf("workspace list named no workspace: %v", err)
	}
	workspace := listed.Items[0].ID
	if me.WorkspaceID != nil {
		workspace = *me.WorkspaceID
	}

	byName := map[string]*command{}
	for _, cmd := range everyCommand(t) {
		byName[cmd.tool.Name] = cmd
	}
	runTool := func(tool string, args map[string]any) string {
		return cliRun(commandLine(t, byName[tool], args, workspace)...)
	}
	firsts := map[string]string{}
	first := func(list string) string {
		if _, read := firsts[list]; !read {
			firsts[list] = firstID(runTool(list, nil))
		}
		return firsts[list]
	}
	for _, e := range server.Catalog() {
		switch {
		case e.Writes, e.Unsmoked != "", slices.Contains(docsTools, e.Name):
			continue // a Read only token is refused every write, and the docs commands are called below
		case e.Organization && me.WorkspaceID != nil:
			continue // the API takes it from an organization token alone
		case e.Capability != server.NoCapability && !slices.Contains(readOnlyPreset(), e.Capability):
			continue // the CLI offers every command, and a Read only token lacks these; run_test.go calls them
		}
		args, whole := e.ExampleArgs(time.Now().UTC(), first)
		if !whole {
			t.Logf("%s: left out, the workspace holds nothing it reads", byName[e.Name].name)
			continue
		}
		runTool(e.Name, args)
	}
	if firsts["list_cost_reports"] == "" {
		t.Fatal("no saved report was listed, so its data was never read; smoke with a token whose first workspace holds one")
	}

	// The docs commands need no token, and reach the docs portal rather than the API under test.
	if !docs {
		return
	}
	var found struct {
		Results []struct {
			URL string `json:"url"`
		} `json:"results"`
	}
	if out := cliRun("docs", "search", "--search", smokeDocsAsk); json.Unmarshal([]byte(out), &found) != nil || len(found.Results) == 0 {
		t.Fatalf("docs search found nothing: %s", out)
	}
	if out := cliRun("docs", "read", "--url", found.Results[0].URL); !strings.Contains(out, `"markdown"`) {
		t.Fatalf("docs read read nothing at %s: %.200s", found.Results[0].URL, out)
	}
}

func takesFlag(cmd *command, flag string) bool {
	for _, p := range cmd.params {
		if p.flag == flag {
			return true
		}
	}
	return false
}

// firstID is the id of the first item a listing's JSON holds, empty when it holds none.
func firstID(out string) string {
	var listed struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(out), &listed) != nil || len(listed.Items) == 0 {
		return ""
	}
	return listed.Items[0].ID
}

// flagsFor writes a tool's arguments as cmd's flags, in the flags' order.
func flagsFor(t *testing.T, cmd *command, args map[string]any) []string {
	t.Helper()
	var flags []string
	for _, p := range cmd.params {
		value, given := args[p.name]
		if !given {
			continue
		}
		switch v := value.(type) {
		case string:
			flags = append(flags, "--"+p.flag, v)
		case []string:
			for _, one := range v {
				flags = append(flags, "--"+p.flag, one)
			}
		default:
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			flags = append(flags, "--"+p.flag+"="+string(raw))
		}
	}
	return flags
}

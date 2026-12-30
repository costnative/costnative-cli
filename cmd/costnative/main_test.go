package main

import (
	"errors"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
)

// mainEnv makes the test binary run main instead of the tests, so a test can run the CLI as a
// real process and read its exit status, the way a script does.
const mainEnv = "COSTNATIVE_CLI_TEST_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(mainEnv) == "1" {
		// The developer's own sign-in never reaches a test, as their token does not (withoutCostnative).
		newSignIn = func(func(string) string) *signIn { return nil }
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestExitStatuses(t *testing.T) {
	_, srv := newFakeAPI(t, map[string]token{tokenSecret: {name: "cli", capabilities: catalogCapabilities()}})
	for name, tc := range map[string]struct {
		env  []string
		args []string
		want int
	}{
		"success":      {[]string{"COSTNATIVE_API_TOKEN=" + tokenSecret, "COSTNATIVE_BASE_URL=" + srv.URL}, []string{"budget", "list", "--workspace-id", ownWS}, exitOK},
		"version":      {nil, []string{"version"}, exitOK},
		"failed call":  {[]string{"COSTNATIVE_API_TOKEN=" + tokenSecret, "COSTNATIVE_BASE_URL=http://127.0.0.1:1"}, []string{"budget", "list", "--workspace-id", ownWS}, exitFailed},
		"usage":        {nil, []string{"budget", "list", "--nope"}, exitUsage},
		"no arguments": {nil, nil, exitUsage},
		"no token":     {nil, []string{"budget", "list", "--workspace-id", ownWS}, exitAccess},
		"refused":      {[]string{"COSTNATIVE_API_TOKEN=cfk_org_wrong", "COSTNATIVE_BASE_URL=" + srv.URL}, []string{"budget", "list", "--workspace-id", ownWS}, exitAccess},
	} {
		t.Run(name, func(t *testing.T) {
			// The child runs main before the testing package parses a flag, so it reads args as the CLI's.
			cmd := exec.Command(os.Args[0], tc.args...)
			cmd.Env = append(withoutCostnative(os.Environ()), append(tc.env, mainEnv+"=1")...)
			out, err := cmd.Output()
			code := 0
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if code != tc.want {
				t.Errorf("exit %d, want %d; stdout %q", code, tc.want, out)
			}
		})
	}
}

func TestBuildVersion(t *testing.T) {
	for name, tc := range map[string]struct {
		linked   string
		recorded string
		ok       bool
		want     string
	}{
		"a release keeps the version linked into it":  {"0.1.2", "v0.1.1", true, "0.1.2"},
		"go install takes the version it fetched":     {unreleased, "v0.1.2", true, "0.1.2"},
		"a build of a working tree stays unreleased":  {unreleased, "(devel)", true, unreleased},
		"a build that recorded nothing is unreleased": {unreleased, "", true, unreleased},
		"a build without build info stays unreleased": {unreleased, "v0.1.2", false, unreleased},
	} {
		t.Run(name, func(t *testing.T) {
			info := &debug.BuildInfo{Main: debug.Module{Version: tc.recorded}}
			if got := buildVersion(tc.linked, info, tc.ok); got != tc.want {
				t.Errorf("buildVersion(%q, %q, %t) = %q, want %q", tc.linked, tc.recorded, tc.ok, got, tc.want)
			}
		})
	}
}

// withoutCostnative drops the variables the CLI reads, so the developer's own token never reaches a
// test.
func withoutCostnative(env []string) []string {
	var kept []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, "COSTNATIVE_") {
			kept = append(kept, kv)
		}
	}
	return kept
}

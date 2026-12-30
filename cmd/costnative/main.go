// Command costnative is Costnative on the command line and in an AI assistant: each tool of the MCP
// server is a command, so costnative cost query calls query_costs in process, with flags from its
// input schema, and prints its result as JSON, or as a table on a terminal, and costnative mcp serve
// serves the same tools to an assistant.
package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/costnative/costnative-cli/internal/docs"
	"github.com/costnative/costnative-cli/internal/server"
)

// unreleased is the version of a build nothing gave one.
const unreleased = "dev"

// version is set at release by -ldflags "-X main.version=...", which reaches only a variable that
// starts as a constant, so main and not this line asks the build for the version go install recorded.
var version = unreleased

// The exit statuses, which scripts and agents branch on.
const (
	exitOK     = 0
	exitFailed = 1 // the call failed
	exitUsage  = 2 // the command line is wrong
	exitAccess = 3 // no token, a base URL refused, 401 or 403, or a tool the token is not served
	// a threshold the user set was exceeded: cost-estimate submit's --fail-above
	exitThreshold = 4
)

// apiAttemptTimeout bounds each attempt at an API call; a variable only so tests can shorten it.
var apiAttemptTimeout = server.APIAttemptTimeout

// maxRetryAfter is the longest wait the API asks for that a call waits out before sending again. It
// sits under the 30 seconds the API asks for with every 503 and 504, so those go straight back: the
// 503 that ends a read the API gave up on after 90 seconds returns after one attempt, with the API's
// advice to narrow the read. That holds only while the Retry-After the API sends when a request times
// out stays above this cap. At or under it, the read the API gave up on would be sent again. Rate
// limits are waited out for up to 29 seconds in all, and the one whose wait would pass that goes back
// with its wait. Only a failure that names no wait, such as a bare 5xx from a proxy in front of the
// API, still gets the client's backoff.
const maxRetryAfter = 29 * time.Second

// buildVersion is the version linked into the build, or, when none was, the module version the build
// recorded, which go install records for the version it fetched. It has no leading v, as a release's has none.
func buildVersion(linked string, info *debug.BuildInfo, ok bool) string {
	if linked != unreleased || !ok || !strings.HasPrefix(info.Main.Version, "v") {
		return linked
	}
	return strings.TrimPrefix(info.Main.Version, "v")
}

func main() {
	info, ok := debug.ReadBuildInfo()
	version = buildVersion(version, info, ok)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, &cli{
		args:       os.Args[1:],
		getenv:     os.Getenv,
		stdin:      os.Stdin,
		stdout:     os.Stdout,
		stderr:     os.Stderr,
		stdoutTTY:  isTerminal(os.Stdout),
		stderrTTY:  isTerminal(os.Stderr),
		width:      terminalWidth(os.Stdout),
		executable: os.Executable,
		lookPath:   exec.LookPath,
		homeDir:    os.UserHomeDir,
		workingDir: os.Getwd,
		signIn:     newSignIn(os.Getenv),
	})
	stop()
	os.Exit(code)
}

// cli is one invocation: its arguments, environment, streams, where mcp install looks, and the
// stored sign-in.
type cli struct {
	args       []string
	getenv     func(string) string
	stdin      io.Reader // read for a JSON flag given as @- alone
	stdout     io.Writer
	stderr     io.Writer
	stdoutTTY  bool
	stderrTTY  bool
	width      int // of stdout's terminal in characters, 0 when it is none or does not say
	executable func() (string, error)
	lookPath   func(string) (string, error)
	homeDir    func() (string, error)
	workingDir func() (string, error)
	// signIn reaches the sign-in costnative login keeps; nil leaves commands to COSTNATIVE_API_TOKEN
	// alone, as the tests that need no sign-in build the cli.
	signIn *signIn
	// docs is where the docs commands read the documentation; the public portal when nil.
	docs *docs.Source
}

// isTerminal reports whether f is a character device, as a terminal is and a pipe or file is not.
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

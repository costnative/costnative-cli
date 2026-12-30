package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/costnative"
	"github.com/costnative/costnative-cli/internal/server"
)

// command is one tool as a command.
type command struct {
	name       string // a noun and a verb, such as "cost-report list"
	summary    string // what it does, in one line for a person
	tool       *mcp.Tool
	capability costnative.APITokenCapability
	writes     bool // the tool creates or changes objects, which only an organization that lets AI agents write is served
	// organization says the API takes the tool's call from an organization token alone.
	organization bool
	// everyWorkspace says it reads every workspace the token reaches when none is named.
	everyWorkspace bool
	params         []param
	example        string // the flags of a call that works, or empty
	// columns are the fields a list's table shows, the ones to keep first, and readsOne the argument that
	// reads one of its rows whole.
	columns  []string
	readsOne string
}

// noun is the first word of the command's name, which groups the help.
func (cmd *command) noun() string {
	noun, _, _ := strings.Cut(cmd.name, " ")
	return noun
}

// loadCommands lists every tool in the registry as a command, in the registry's order. It builds a
// server for an organization token carrying every capability the tools need, in an organization that
// lets AI agents write, without asking the API, which Build never does, so help and flag parsing need no
// token. The list follows from the binary's catalog alone, so a process lists it once: a run reads it,
// and the tests' hundreds of in-process runs share it rather than each building the server again.
var loadCommands = sync.OnceValues(func() ([]*command, error) { return listCommands(context.Background()) })

func listCommands(ctx context.Context) ([]*command, error) {
	catalog := server.Catalog()
	srv, err := server.Build(nil, everyCapability(), server.Options{Version: version, FullPages: true})
	if err != nil {
		return nil, err
	}
	cs, done, err := connect(ctx, srv)
	if err != nil {
		return nil, err
	}
	defer done()
	tools := map[string]*mcp.Tool{}
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("listing the tools: %w", err)
		}
		tools[tool.Name] = tool
	}
	commands := make([]*command, 0, len(catalog))
	for _, e := range catalog {
		tool, ok := tools[e.Name]
		if !ok {
			return nil, fmt.Errorf("the server does not list the tool %s its catalog names", e.Name)
		}
		params, err := paramsOf(tool.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("tool %s: %w", e.Name, err)
		}
		commands = append(commands, &command{name: e.Command, summary: e.Summary, tool: tool, capability: e.Capability, writes: e.Writes,
			organization: e.Organization, everyWorkspace: e.EveryWorkspace, params: params, example: exampleFlags(e, params, time.Now()),
			columns: e.Columns, readsOne: e.ReadsOne})
	}
	return commands, nil
}

// everyCapability is an organization token carrying every capability the tools need, in an
// organization that lets AI agents write: what a server built without asking the API serves, every tool.
func everyCapability() *costnative.Me {
	me := &costnative.Me{TokenType: costnative.APITokenTypeOrganization, IsAgentWriteAllowed: true}
	for _, e := range server.Catalog() {
		me.Capabilities = append(me.Capabilities, e.Capability)
	}
	return me
}

// connect connects an MCP client to srv in process; done closes both ends.
func connect(ctx context.Context, srv *mcp.Server) (*mcp.ClientSession, func(), error) {
	clientT, serverT := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, serverT, nil)
	if err != nil {
		return nil, nil, err
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "costnative", Version: version}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		_ = ss.Close()
		return nil, nil, err
	}
	return cs, func() {
		_ = cs.Close()
		_ = ss.Close()
	}, nil
}

// The words that are commands of their own, beside the tools'.
const (
	wordHelp     = "help"
	wordVersion  = "version"
	wordLogin    = "login"
	wordLogout   = "logout"
	wordWhoami   = "whoami"
	wordMCP      = "mcp"
	wordEstimate = "cost-estimate"

	mcpInstall = "install"
	mcpServe   = "serve"
)

// ownCommands are the commands that are no tool, in the order the help lists them.
var ownCommands = []struct{ name, summary, help string }{
	{wordLogin, "Sign in through the browser, so commands run without COSTNATIVE_API_TOKEN", loginHelp},
	{wordLogout, "Revoke the sign-in and forget it on this machine", logoutHelp},
	{wordWhoami, "Show what the API says of the token: its name, workspace and capabilities", whoamiHelp},
	{wordEstimate + " " + estimateSubmit, "Post a pull request's Infracost estimate, from any CI", submitHelp},
	{wordEstimate + " " + estimateApply, "Record that a pull request's change was applied, with its resources' ids", applyHelp},
	{wordMCP + " " + mcpInstall, "Print or write the entry that starts the MCP server in an assistant", installHelp},
	{wordMCP + " " + mcpServe, "Serve your Costnative data to an assistant, as the entry does", serveHelp},
}

func isHelp(arg string) bool {
	return slices.Contains([]string{"--help", "-help", "-h"}, arg)
}

func run(ctx context.Context, c *cli) int {
	if len(c.args) > 0 && slices.Contains([]string{wordVersion, "--version", "-version"}, c.args[0]) {
		return c.print(version + "\n")
	}
	commands, err := loadCommands()
	if err != nil {
		return c.fail(exitFailed, err.Error())
	}
	if len(c.args) == 0 {
		c.warn(usageText(commands))
		return exitUsage
	}
	if c.args[0] == wordHelp || isHelp(c.args[0]) {
		return c.help(commands, c.args[1:])
	}
	output := outputJSON
	if c.stdoutTTY {
		output = outputTable
	}
	switch c.args[0] {
	case wordWhoami:
		return c.whoami(ctx, c.args[1:], output)
	case wordLogin:
		return c.login(ctx, c.args[1:])
	case wordLogout:
		return c.logout(ctx, c.args[1:])
	case wordEstimate:
		if len(c.args) > 1 && (c.args[1] == estimateSubmit || c.args[1] == estimateApply) {
			return c.estimate(ctx, c.args[1], c.args[2:], output)
		}
	case wordMCP:
		if len(c.args) > 1 && c.args[1] == mcpInstall {
			return c.install(c.args[2:])
		}
		if len(c.args) > 1 && c.args[1] == mcpServe {
			return c.serve(ctx, c.args[2:])
		}
	}
	cmd, rest := find(commands, c.args)
	if cmd == nil {
		if len(c.args) > 1 && isHelp(c.args[1]) {
			return c.help(commands, c.args[:1])
		}
		return c.unknown(commands, c.args)
	}
	args, output, err := parseArgs(cmd.name, cmd.params, rest, output)
	if errors.Is(err, errHelp) {
		return c.print(commandHelp(cmd, commands))
	}
	if err == nil {
		err = c.readJSONFiles(cmd.params, args)
	}
	if err != nil {
		return c.fail(exitUsage, err.Error()+"; costnative "+cmd.name+" --help lists its flags")
	}
	return c.call(ctx, commands, cmd, args, output)
}

// help prints what words name: the whole program, a noun's commands or one command.
func (c *cli) help(commands []*command, words []string) int {
	if len(words) == 0 {
		return c.print(usageText(commands))
	}
	for _, own := range ownCommands {
		if own.name == strings.Join(words, " ") {
			return c.print(own.help)
		}
	}
	if cmd, _ := find(commands, words); cmd != nil {
		return c.print(commandHelp(cmd, commands))
	}
	if len(words) == 1 {
		if text := nounHelp(commands, words[0]); text != "" {
			return c.print(text)
		}
	}
	return c.unknown(commands, words)
}

// find is the command args start with and the arguments after its name, or nil.
func find(commands []*command, args []string) (*command, []string) {
	for _, cmd := range commands {
		words := strings.Fields(cmd.name)
		if len(args) >= len(words) && slices.Equal(args[:len(words)], words) {
			return cmd, args[len(words):]
		}
	}
	return nil, nil
}

// unknown reports a command line naming no command this binary has, with the command it is close to, else
// the commands of its noun, else every command.
func (c *cli) unknown(commands []*command, args []string) int {
	text := nounHelp(commands, args[0])
	typed := args[0]
	if len(args) > 1 && !strings.HasPrefix(args[1], "-") {
		typed += " " + args[1]
	}
	name := meant(commands, args)
	switch {
	case text != "" && len(args) == 1:
		c.warn("costnative: " + escape(args[0]+" needs a verb after it") + "\n\n" + text)
	case name != "":
		c.warn("costnative: " + escape(fmt.Sprintf("unknown command %q; did you mean costnative %s?", typed, name)) + "\n")
		if verbs := nounHelp(commands, name); verbs != "" {
			c.warn("\n" + verbs)
		}
	case text != "":
		c.warn("costnative: " + escape(fmt.Sprintf("unknown command %q", args[0]+" "+args[1])) + "\n\n" + text)
	default:
		c.warn("costnative: " + escape(fmt.Sprintf("unknown command %q", args[0])) + "\n\n" + usageText(commands))
	}
	return exitUsage
}

// The names the program's requests carry in their user agent, which the audit log stores beside a
// change: the command line's, and the MCP server's.
const (
	cliUserAgent    = "costnative"
	serverUserAgent = "costnative-mcp"
)

// client is the command line's API client. On failure it returns the exit status the failure has
// already been reported with.
func (c *cli) client(ctx context.Context) (*costnative.Client, int) {
	auth, err := c.credentials(ctx)
	if err != nil {
		return nil, c.fail(accessExit(err), err.Error())
	}
	client, err := auth.client(cliUserAgent)
	if err != nil {
		return nil, c.fail(exitAccess, err.Error())
	}
	return client, exitOK
}

// me asks the API which token the environment carries. On failure it returns the exit status the
// failure has already been reported with.
func (c *cli) me(ctx context.Context) (*costnative.Client, *costnative.Me, int) {
	client, code := c.client(ctx)
	if code != exitOK {
		return nil, nil, code
	}
	me, err := client.GetMe(ctx)
	if err != nil {
		return nil, nil, c.failure(server.ToolError(err).Error())
	}
	return client, me, exitOK
}

// call runs cmd's tool for the environment's token and prints its result. A tool the token is not
// served is refused before the tool reads anything. A tool that needs no capability, a docs
// command, needs no token either: it reads Costnative's public documentation and never the API.
func (c *cli) call(ctx context.Context, commands []*command, cmd *command, args map[string]any, output outputFormat) int {
	if cmd.capability == server.NoCapability {
		srv, err := server.Build(nil, everyCapability(), server.Options{Version: version, Docs: c.docs, FullPages: true})
		if err != nil {
			return c.fail(exitFailed, err.Error())
		}
		return c.callTool(ctx, srv, commands, cmd, args, output)
	}
	client, me, code := c.me(ctx)
	if code != exitOK {
		return code
	}
	if cmd.organization && me.TokenType != costnative.APITokenTypeOrganization {
		return c.fail(exitAccess, fmt.Sprintf("the API token %q is a %s token, and %s needs an organization token; "+
			"create one under Settings, API tokens", me.TokenName, me.TokenType, cmd.name))
	}
	if !slices.Contains(me.Capabilities, cmd.capability) {
		preset := "from the Read only preset"
		if cmd.writes {
			preset = "carrying it"
		}
		return c.fail(exitAccess, fmt.Sprintf("the API token %q lacks the %s capability %s needs; "+
			"create one under Settings, API tokens %s", me.TokenName, cmd.capability, cmd.name, preset))
	}
	if cmd.writes && !me.IsAgentWriteAllowed {
		return c.fail(exitAccess, agentWritesRefused)
	}
	if code := c.fillWorkspace(cmd, me, args); code != exitOK {
		return code
	}
	srv, err := server.Build(client, me, server.Options{Version: version, Docs: c.docs, FullPages: true})
	if err != nil {
		return c.fail(exitAccess, err.Error())
	}
	return c.callTool(ctx, srv, commands, cmd, args, output)
}

// agentWritesRefused says why the organization's setting holds for a person at a terminal too.
const agentWritesRefused = "nothing was changed: an assistant can run this command line, so it counts as an AI agent, and " +
	"this organization does not let AI agents create and change objects; an Owner can turn on " + server.AgentWritesSetting

// agentWritesDisabled is the code of the API's refusal of an agent's write.
const agentWritesDisabled = "agent_writes_disabled"

// callTool calls cmd's tool on srv and prints its result.
func (c *cli) callTool(ctx context.Context, srv *mcp.Server, commands []*command, cmd *command, args map[string]any, output outputFormat) int {
	cs, done, err := connect(ctx, srv)
	if err != nil {
		return c.fail(exitFailed, err.Error())
	}
	defer done()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: cmd.tool.Name, Arguments: args})
	if err != nil {
		if ctx.Err() != nil {
			return c.fail(exitFailed, "interrupted")
		}
		return c.fail(exitFailed, err.Error())
	}
	text, err := resultText(res)
	if err != nil {
		return c.fail(exitFailed, err.Error())
	}
	if res.IsError {
		// A call its tool refuses before it asks the API anything is a wrong command line, as a flag the
		// parser refuses is.
		if refused, wrong := server.Refused(res); wrong {
			if len(refused) > 0 {
				text = inFlags(refused, cmd)
			}
			return c.fail(exitUsage, strings.TrimSuffix(inCommands(text, cmd, commands), ".")+"; costnative "+cmd.name+" --help lists its flags")
		}
		return c.failure(inCommands(text, cmd, commands))
	}
	return c.writeAnswer([]byte(text), output, cmd, args)
}

// inFlags writes the arguments a tool refused as the flags they were given in.
func inFlags(refused []server.RefusedArgument, cmd *command) string {
	sentences := make([]string, len(refused))
	for i, r := range refused {
		name, problem := r.Name, r.Problem
		if strings.HasPrefix(name, clearArgument) {
			problem = snakeCase.ReplaceAllStringFunc(problem, hyphened)
		}
		for _, p := range cmd.params {
			// A flag of a list or of JSON is refused for a place in it: values[0].date.
			if rest, ok := strings.CutPrefix(name, p.name); ok && (rest == "" || strings.ContainsAny(rest[:1], ".[")) {
				name = "--" + p.flag + rest
				break
			}
		}
		sentences[i] = name + " " + problem
	}
	return strings.Join(sentences, "; ")
}

// writeResult prints a result in output's form.
func (c *cli) writeResult(raw []byte, output outputFormat) int {
	var err error
	if output == outputTable {
		err = writeTable(c.stdout, raw)
	} else {
		err = writeJSON(c.stdout, raw, c.stdoutTTY)
	}
	if err != nil {
		return c.fail(exitFailed, err.Error())
	}
	return exitOK
}

// resultText is a result's JSON, or its error's text.
func resultText(res *mcp.CallToolResult) (string, error) {
	for _, content := range res.Content {
		if t, ok := content.(*mcp.TextContent); ok {
			return t.Text, nil
		}
	}
	return "", errNoResult
}

// apiFailure is the ApiError a refused call carries, as server.ToolError writes it.
type apiFailure struct {
	Status  int    `json:"status"`
	Code    string `json:"code"`
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	TraceID string `json:"traceId"`
}

// failure reports a failed call: the ApiError JSON as is off a terminal, one line on one, or the
// error's text when it is no ApiError. 401 and 403 are access failures; the rest failed calls.
func (c *cli) failure(text string) int {
	var f apiFailure
	if err := json.Unmarshal([]byte(text), &f); err != nil || f.Status == 0 {
		return c.fail(exitFailed, text)
	}
	code := exitFailed
	if f.Status == 401 || f.Status == 403 {
		code = exitAccess
	}
	if f.Code == agentWritesDisabled {
		return c.fail(code, agentWritesRefused)
	}
	if !c.stderrTTY {
		c.warn(text + "\n")
		return code
	}
	line := fmt.Sprintf("%d", f.Status)
	if f.Code != "" {
		line += " " + f.Code
	}
	// The detail already carries the field errors it does not state itself (costnative.CostnativeError.Message).
	line += ": " + firstNonEmpty(f.Detail, f.Title)
	if f.TraceID != "" {
		line += " (trace " + f.TraceID + ")"
	}
	return c.fail(code, line)
}

// fail prints one line to stderr and returns code.
func (c *cli) fail(code int, msg string) int {
	c.warn("costnative: " + escape(msg) + "\n")
	return code
}

// warn writes text to stderr. A stderr that cannot be written leaves nowhere to say so, and the exit
// status still tells.
func (c *cli) warn(text string) {
	_, _ = io.WriteString(c.stderr, text)
}

// print writes text to stdout: a success, unless stdout cannot be written.
func (c *cli) print(text string) int {
	if _, err := io.WriteString(c.stdout, text); err != nil {
		return c.fail(exitFailed, err.Error())
	}
	return exitOK
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// usageText lists the nouns with their verbs: the 100 commands themselves stand in each noun's help.
func usageText(commands []*command) string {
	verbs := map[string][]string{}
	add := func(name string) {
		noun, verb, _ := strings.Cut(name, " ")
		verbs[noun] = append(verbs[noun], verb)
	}
	for _, cmd := range commands {
		add(cmd.name)
	}
	var own strings.Builder
	for _, o := range ownCommands {
		if strings.Contains(o.name, " ") {
			add(o.name)
			continue
		}
		own.WriteString("  " + o.name + "\t" + o.summary + "\n")
	}
	for _, cmd := range commands {
		if !strings.Contains(cmd.name, " ") {
			own.WriteString("  " + cmd.name + "\t" + cmd.summary + "\n")
			delete(verbs, cmd.name)
		}
	}
	var list strings.Builder
	for _, noun := range slices.Sorted(maps.Keys(verbs)) {
		list.WriteString("  " + noun + "\t" + strings.Join(verbs[noun], ", ") + "\n")
	}
	return `costnative reads and manages your cloud costs in Costnative from the command line.

Usage: costnative <command> [flags], such as costnative cost-report list

Run 'costnative login' to sign in through the browser, or set COSTNATIVE_API_TOKEN to an API token
(Settings, API tokens, the Read only preset), which wins over a sign-in. Set COSTNATIVE_BASE_URL only
to reach another API than https://api.costnative.com.

A command for one workspace takes --workspace-id, else COSTNATIVE_WORKSPACE_ID, else the token's own
workspace, else the default workspace costnative whoami names.

Commands:
` + aligned(own.String()) + `
Commands of two words:
` + aligned(list.String()) + `
Run 'costnative <noun> --help' for what each of its commands does, 'costnative <command> --help' for
a command's flags, and 'costnative version' for the version. Output is JSON unless stdout is a
terminal, and --output json or --output table chooses.

Exit status: 0 success, 1 the call failed, 2 a wrong command line, 3 no access (no token or
sign-in, a refused base URL, a token or sign-in the API refuses or the browser denied, a token
without the capability the command needs, or a command that changes objects where the organization
does not let AI agents do that, as which the command line counts; run costnative login again when a
sign-in ended), 4 a threshold you set was exceeded (cost-estimate submit --fail-above).
`
}

// nounHelp lists a noun's commands, or is empty for a word that is no noun.
func nounHelp(commands []*command, noun string) string {
	var list strings.Builder
	for _, cmd := range commands {
		if cmd.noun() == noun && cmd.name != noun {
			list.WriteString("  costnative " + cmd.name + "\t" + cmd.summary + "\n")
		}
	}
	for _, own := range ownCommands {
		if strings.HasPrefix(own.name, noun+" ") {
			list.WriteString("  costnative " + own.name + "\t" + own.summary + "\n")
		}
	}
	if list.Len() == 0 {
		return ""
	}
	return "Usage: costnative " + noun + " <command> [flags]\n\nCommands:\n" + aligned(list.String()) +
		"\nRun 'costnative " + noun + " <command> --help' for a command's flags.\n"
}

// commandHelp describes one command and its flags.
func commandHelp(cmd *command, commands []*command) string {
	synopsis := "costnative " + cmd.name
	for _, p := range cmd.params {
		switch {
		case p.required && p.kind == kindBool:
			synopsis += " --" + p.flag
		case p.required:
			synopsis += " --" + p.flag + " <" + placeholder(p.kind) + ">"
		}
	}
	var flags strings.Builder
	for _, p := range cmd.params {
		flagText := "--" + p.flag
		if p.kind == kindBool {
			flagText += "=" + placeholder(p.kind)
		} else {
			flagText += " <" + placeholder(p.kind) + ">"
		}
		desc := inCommands(p.description, cmd, commands)
		if p.name == workspaceArgument {
			desc = cmd.workspaceHelp()
		}
		if p.required {
			desc = "required: " + desc
		}
		if len(p.values) > 0 {
			desc += " (one of " + strings.Join(p.values, ", ") + ")"
		}
		switch {
		case p.kind == kindStrings && p.commas:
			desc += " (repeat the flag for each, or put commas between them)"
		case p.kind == kindStrings:
			desc += " (repeat the flag for each)"
		case p.kind == kindJSON:
			desc += " (@<file> reads it from a file, @- from stdin)"
		}
		flags.WriteString("  " + flagText + "\t" + desc + "\n")
	}
	outputs := "JSON unless stdout is a terminal"
	if len(cmd.columns) > 0 {
		outputs += "; a table holds the main fields that fit, json for every field"
	}
	flags.WriteString("  --output <json|table>\t" + outputs + "\n")
	example := ""
	if cmd.example != "" {
		example = "Example:\n  costnative " + cmd.name + cmd.example + "\n\n"
	}
	return "Usage: " + synopsis + " [flags]\n\n" + cmd.summary + cmd.access() + ".\n\n" + example + "Flags:\n" + aligned(flags.String())
}

// access is what the command's token needs, as the end of its summary.
func (cmd *command) access() string {
	if cmd.capability == server.NoCapability {
		return ""
	}
	token := "a token"
	if cmd.organization {
		token = "an organization token"
	}
	return fmt.Sprintf(", with %s that carries %s", token, cmd.capability)
}

// snakeCase is a word as the tools and their arguments are named.
var snakeCase = regexp.MustCompile(`[a-z]+(?:_[a-z]+)+`)

// clearCall is a clear argument as a tool's refusal spells one for an assistant.
var clearCall = regexp.MustCompile(`clear \["(\w+)"\]`)

// inCommands writes text a tool has for an assistant in the command line's words: another tool as
// its command, and an argument of cmd as its flag.
func inCommands(text string, cmd *command, commands []*command) string {
	text = clearCall.ReplaceAllStringFunc(text, func(call string) string {
		return "--clear " + hyphened(clearCall.FindStringSubmatch(call)[1])
	})
	return snakeCase.ReplaceAllStringFunc(text, func(word string) string {
		for _, other := range commands {
			if other.tool.Name == word {
				return "costnative " + other.name
			}
		}
		for _, p := range cmd.params {
			if p.name == word {
				return "--" + p.flag
			}
		}
		return word
	})
}

func placeholder(k kind) string {
	switch k {
	case kindInteger:
		return "integer"
	case kindNumber:
		return "number"
	case kindBool:
		return "true|false"
	case kindJSON:
		return "json array"
	}
	return "string"
}

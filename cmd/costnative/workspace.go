package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/costnative/costnative-cli/internal/config"
	"github.com/costnative/costnative-cli/internal/costnative"
)

const (
	// workspaceArgument is the argument every tool for one workspace names it in.
	workspaceArgument = "workspace_id"
	workspacePrefix   = "wsp_"
)

// fillWorkspace names the workspace a command line left out, in the order every command has: the
// variable, the token's own, which the server reads by itself, and the one the API names as the default.
// A command that reads every workspace takes the variable, which the caller set, and never the API's
// default, which would answer part of the cost as the whole. A flag that was given stays, a blank one too:
// it names no workspace, and its tool says so.
func (c *cli) fillWorkspace(cmd *command, me *costnative.Me, args map[string]any) int {
	if _, given := args[workspaceArgument]; given || !cmd.takes(workspaceArgument) {
		return exitOK
	}
	named, code := c.workspaceVariable()
	if code == exitOK {
		code = c.reaches(me, named)
	}
	switch {
	case code != exitOK:
		return code
	case named != "":
		args[workspaceArgument] = named
	case me.WorkspaceID == nil && me.DefaultWorkspaceID != nil && !cmd.everyWorkspace:
		args[workspaceArgument] = *me.DefaultWorkspaceID
	}
	return exitOK
}

// workspaceVariable is the workspace the environment names, empty when it names none. A value that is no
// id is a wrong command line rather than no value, since the command would then read another workspace.
func (c *cli) workspaceVariable() (string, int) {
	named := strings.TrimSpace(c.getenv(config.EnvWorkspaceID))
	if named != "" && !strings.HasPrefix(named, workspacePrefix) {
		return "", c.fail(exitUsage, fmt.Sprintf("%s is %q, and a workspace's id starts with %s; costnative workspace list names them",
			config.EnvWorkspaceID, named, workspacePrefix))
	}
	return named, exitOK
}

// reaches refuses the workspace the variable names to a token of another one. The API's own refusal would not say
// where the workspace came from.
func (c *cli) reaches(me *costnative.Me, named string) int {
	if named == "" || me.WorkspaceID == nil || *me.WorkspaceID == named {
		return exitOK
	}
	return c.fail(exitAccess, fmt.Sprintf("%s names %s, and the API token %q reaches only %s; unset the variable, or name the workspace with --workspace-id",
		config.EnvWorkspaceID, named, me.TokenName, *me.WorkspaceID))
}

// estimateWorkspace is the workspace a cost-estimate whose command line names none is for, or none and the
// exit status the run ends with.
func (c *cli) estimateWorkspace(ctx context.Context, client *costnative.Client, o estimateOptions) (string, int) {
	named, code := c.workspaceVariable()
	if code != exitOK {
		return "", code
	}
	me, err := client.GetMe(ctx)
	switch {
	case err != nil && named != "":
		// The run needs no answer here to go on: the files are still to be refused, and the write reports the outage.
		return named, exitOK
	case err != nil:
		return "", c.requestFailed(ctx, o, err)
	}
	if code := c.reaches(me, named); code != exitOK {
		return "", code
	}
	switch {
	case named != "":
		return named, exitOK
	case me.WorkspaceID != nil:
		return *me.WorkspaceID, exitOK
	case me.DefaultWorkspaceID != nil:
		return *me.DefaultWorkspaceID, exitOK
	}
	return "", c.fail(exitUsage, "missing --"+flagWorkspaceID+"; costnative workspace list names the workspaces")
}

// takes reports whether the command's tool has an argument of that name.
func (cmd *command) takes(argument string) bool {
	for _, p := range cmd.params {
		if p.name == argument {
			return true
		}
	}
	return false
}

// workspaceHelp is where the command finds its workspace, which differs from what its tool tells an
// assistant: a server asks for it.
func (cmd *command) workspaceHelp() string {
	last := "the default costnative whoami names"
	if cmd.everyWorkspace {
		last = "every workspace"
	}
	return "default: " + config.EnvWorkspaceID + ", then the token's own, then " + last
}

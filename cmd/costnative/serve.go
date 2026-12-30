package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/server"
)

const serveHelp = `Usage: costnative mcp serve

Serves your Costnative data to an AI assistant over the Model Context Protocol, on stdin and stdout,
with the tools the token's capabilities allow. An MCP client starts it, and costnative mcp install
writes the entry that does. It uses COSTNATIVE_API_TOKEN, or else the sign-in costnative login kept,
and logs to stderr.
`

// serve runs mcp serve on the process's stdin and stdout.
func (c *cli) serve(ctx context.Context, argv []string) int {
	_, _, err := parseArgs("mcp serve", nil, argv, outputJSON)
	if errors.Is(err, errHelp) {
		return c.print(serveHelp)
	}
	if err != nil {
		return c.fail(exitUsage, err.Error()+"; costnative mcp serve --help says how it is started")
	}
	// stdout carries the protocol, so everything the server says for itself goes to stderr, which
	// MCP clients keep as the server's log.
	logger := slog.New(slog.NewTextHandler(c.stderr, nil))
	if err := c.serveOn(ctx, logger, &mcp.StdioTransport{}); err != nil {
		return c.fail(exitFailed, err.Error())
	}
	return exitOK
}

// serveOn serves the token's tools on transport until the client closes it or ctx ends. A missing or
// refused sign-in stops the start, as a missing token does, rather than the assistant's first call.
func (c *cli) serveOn(ctx context.Context, logger *slog.Logger, transport mcp.Transport) error {
	auth, err := c.credentials(ctx)
	if err != nil {
		return err
	}
	client, err := auth.client(serverUserAgent)
	if err != nil {
		return err
	}
	srv, me, err := server.New(ctx, client, server.Options{Version: version, SignIn: auth.session != nil})
	if err != nil {
		return err
	}
	workspace := ""
	if me.WorkspaceID != nil {
		workspace = *me.WorkspaceID
	}
	logger.Info("serving",
		"version", version, "api", auth.baseURL, "credential", auth.kind(), "token_name", me.TokenName, "token_type", me.TokenType,
		"workspace", workspace, "tools", strings.Join(server.ToolNames(me), ","))
	// A client closing stdin and a signal both end the session; neither is a failure.
	if err := srv.Run(ctx, transport); err != nil && ctx.Err() == nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

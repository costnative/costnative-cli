package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/costnative/costnative-cli/internal/costnative"
	"github.com/costnative/costnative-cli/internal/docs"
)

// refusal is why a handler refuses a call before it asks the API anything: the call itself is wrong, so
// the same one never succeeds. An error that depends on what the API answered is none.
type refusal string

func (r refusal) Error() string { return string(r) }

func refusef(format string, args ...any) error { return refusal(fmt.Sprintf(format, args...)) }

// RefusedArgument is an argument its tool does not take as the call wrote it.
type RefusedArgument struct {
	// Name is the argument, and the place in it: values[0].date.
	Name string `json:"name"`
	// Problem continues a sentence that starts with Name: what is wrong, and a form the tool takes.
	Problem string `json:"problem"`
}

// refusedMeta marks a result as a call refused before any request, for a front-end that tells a wrong
// call from a failed one. It holds the refused arguments, none when the handler refused the call.
const refusedMeta = "com.costnative/refusedArguments"

// Refused reports whether res is a call refused before any request, and the arguments it was refused for.
func Refused(res *mcp.CallToolResult) ([]RefusedArgument, bool) {
	held, marked := res.Meta[refusedMeta]
	if !marked {
		return nil, false
	}
	var refused []RefusedArgument
	raw, err := json.Marshal(held)
	if err == nil {
		err = json.Unmarshal(raw, &refused)
	}
	return refused, err == nil
}

func markRefused(res *mcp.CallToolResult, refused []RefusedArgument) {
	if res.Meta == nil {
		res.Meta = mcp.Meta{}
	}
	res.Meta[refusedMeta] = orEmpty(refused)
}

// validatorsRefusal starts the SDK's error for arguments the input schema refuses, for a rule of the schema
// fitted does not word.
const validatorsRefusal = `validating "arguments": `

// answerRefusals answers a call its tool cannot take in the tool's own words, before the SDK holds the
// arguments to the input schema, whose error names neither the argument nor a form it takes. A tool the
// token is not served says what serves it, for a client that lists tools from before a setting changed.
func (h *handlers) answerRefusals(served []toolDef) mcp.Middleware {
	byName := make(map[string]toolDef, len(served))
	for _, t := range served {
		byName[t.name] = t
	}
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			call, isCall := req.(*mcp.CallToolRequest)
			if !isCall || call.Params == nil {
				return next(ctx, method, req)
			}
			t, isServed := byName[call.Params.Name]
			if !isServed {
				if why := h.unserved(call.Params.Name); why != "" {
					return errorResult(why), nil
				}
				return next(ctx, method, req)
			}
			arguments, refused := accepted(t, call.Params.Arguments)
			if len(refused) > 0 {
				sentences := make([]string, len(refused))
				for i, r := range refused {
					sentences[i] = r.Name + " " + r.Problem + "."
				}
				res := errorResult(strings.Join(sentences, " "))
				markRefused(res, refused)
				return res, nil
			}
			call.Params.Arguments = arguments
			answer, err := next(ctx, method, req)
			if res, ok := answer.(*mcp.CallToolResult); ok && res != nil && res.IsError {
				wordError(res, t.name)
			}
			return answer, err
		}
	}
}

// accepted is raw as the SDK is to read it, and every argument t does not take. Of an empty value it says
// what to send instead, which the schema's own rule, that the text is too short, does not.
func accepted(t toolDef, raw json.RawMessage) (json.RawMessage, []RefusedArgument) {
	schema := inputSchema(t.call.in)
	fit, misfits := fitted(t.name, schema, raw)
	var arguments map[string]any
	if json.Unmarshal(raw, &arguments) != nil {
		return fit, misfits
	}
	refused := emptyValues(schema, t.effect == updates, arguments)
	empty := refused
	for _, m := range misfits {
		if !slices.ContainsFunc(empty, func(e RefusedArgument) bool { return m.Name == e.Name || strings.HasPrefix(m.Name, e.Name+"[") }) {
			refused = append(refused, m)
		}
	}
	return fit, refused
}

func errorResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// wordError marks a handler's refusal, and writes what a reader cannot see in an error's text, which can
// quote a name, as an answer does.
func wordError(res *mcp.CallToolResult, tool string) {
	var refused refusal
	var wrong docs.WrongCall
	if err := res.GetError(); errors.As(err, &refused) || errors.As(err, &wrong) {
		markRefused(res, nil)
	}
	for _, content := range res.Content {
		text, ok := content.(*mcp.TextContent)
		if !ok {
			continue
		}
		if rule, unworded := strings.CutPrefix(text.Text, validatorsRefusal); unworded {
			text.Text = tool + " does not take these arguments: " + rule
			markRefused(res, nil)
		}
		text.Text = Visible(text.Text, "\n\t")
	}
}

// unserved is why the token is not served the tool of that name, empty for a name no tool has.
func (h *handlers) unserved(name string) string {
	tools := h.tools()
	i := slices.IndexFunc(tools, func(t toolDef) bool { return t.name == name })
	if i < 0 {
		return ""
	}
	t := tools[i]
	switch {
	case !reaches(h.me, t.catalogEntry()):
		return fmt.Sprintf("%s needs an organization token, and this one is a %s token.", name, h.me.TokenType)
	case !can(h.me, t.capability):
		return fmt.Sprintf("%s needs %s (“%s”), which this token does not carry.", name, t.capability, capabilityLabels[t.capability])
	}
	return agentWritesDisabledDetail
}

// couldWrite reports whether only the organization's setting keeps the token me describes from the tools
// that write.
func couldWrite(me *costnative.Me, tools []toolDef) bool {
	return slices.ContainsFunc(tools, func(t toolDef) bool {
		return t.effect != reads && reaches(me, t.catalogEntry()) && can(me, t.capability)
	})
}

// writesNote is what the assistant tells a user who asks for a change: whether the token me describes is
// served a tool that writes, and what would let it when it is not.
func writesNote(me *costnative.Me, signIn, served bool, tools []toolDef) string {
	const (
		onlyReads = " only reads: a change needs an API token that carries the capability for it, created under Settings, API tokens"
		saySo     = ". Say so when the user asks for a change."
	)
	note := ""
	switch {
	case served:
		return "This token is served tools that create and change objects."
	case signIn:
		note = "This sign-in" + onlyReads
	case !couldWrite(me, tools):
		note = "This token" + onlyReads
	default:
		return "Tools that create and change objects exist but are off here: an Owner can turn on " + AgentWritesSetting + saySo
	}
	if !me.IsAgentWriteAllowed {
		note += ", and an Owner who turns on " + AgentWritesSetting
	}
	return note + saySo
}

// Package mcpserver serves the Model Context Protocol, so that an AI assistant
// can work in an engagement through the same API everything else uses.
//
// It is a translation and nothing more. A tool is an operation in
// api/openapi.yaml: its name is the operationId, its description is the
// operation's, its input schema is the operation's parameters and request body.
// Calling one builds the HTTP request the tool describes and hands it to the
// server's own handler, middleware and all — so validation, throttling,
// authentication, authorization, blind mode and the activity log apply to a tool
// call because it *is* an API request, not because this package remembered to
// repeat them. It makes no permission decision, and it reads no store.
//
// Which operations are tools is the one thing decided here; see [exposed].
package mcpserver

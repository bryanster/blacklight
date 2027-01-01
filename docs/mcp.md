# MCP

Blacklight serves the [Model Context Protocol](https://modelcontextprotocol.io) at `/mcp`, so an AI
assistant can work in an engagement: read the workbook, build out scenarios from the content library,
record executions and detections, raise findings, and draft a report.

It is on in every deployment and grants nothing new. Each tool is one operation of the
[REST API](api.md), and calling it *is* that API request — same validation, same authorization, same
blind mode, same activity log.

## Connecting

1. Create a [service token](api-tokens.md) with the scopes the assistant needs, and no more.
   `engagements:read`, `content:read` and `reports:read` make a read-only assistant.
2. Point the client at `https://<your-host>/mcp` (Streamable HTTP) with the token as a bearer
   credential.

Claude Code:

```sh
claude mcp add --transport http blacklight https://blacklight.example.com/mcp \
  --header "Authorization: Bearer $BLACKLIGHT_TOKEN"
```

Clients that read a JSON file generally take this shape:

```json
{
  "mcpServers": {
    "blacklight": {
      "type": "http",
      "url": "https://blacklight.example.com/mcp",
      "headers": { "Authorization": "Bearer ${BLACKLIGHT_TOKEN}" }
    }
  }
}
```

A service token is the only credential accepted. A browser session is refused, and there is no OAuth
flow, so a client that can only sign in through OAuth cannot connect.

## What the assistant can do

The client lists the tools the token's scopes allow; a token bound to one engagement is not offered
the content library or `createEngagement`, which it cannot reach. They are named by `operationId`; path and query
parameters are arguments, and a request body goes in the `body` argument.

| Scope | Tools cover |
|---|---|
| `engagements:read` | Engagements, scenarios, steps, executions, evidence metadata, comments, findings, activity |
| `engagements:write` | Creating engagements; creating and editing scenarios, steps, executions, comments and findings; importing a plan |
| `content:read` | ATT&CK, procedure templates, detection rules, emulation plans, custom content |
| `content:write` | Creating and editing custom content |
| `reports:read` | Analytics, reports, published versions, templates |
| `reports:write` | Creating and editing report drafts |

Some things the same token could do over REST are deliberately not tools: every delete; changing
members, an engagement's settings or its status; revealing a blind step; publishing or sharing a
report; managing accounts, tokens, settings and content sources; and transferring files. The list is
an allowlist in [`internal/mcpserver/operations.go`](../internal/mcpserver/operations.go) — a new
API operation is not a tool until it is added there.

This narrows what an assistant is *offered*. It is not a permission: whoever holds the token can
still call the REST API with it. What bounds the token is its scopes, its owner's role, and the
engagement it is bound to.

## Security

- **Engagement text is untrusted input to a model.** Comments, notes, commands and detection rules
  are written by many hands, and some describe attacks. The server tells the model to treat them as
  data, which helps and is not a guarantee. Keep your client's confirmation on for tools that write;
  each tool is marked as read-only or not, and as overwriting or not.
- **What the assistant reads goes to its model provider.** Check that your engagement's rules allow
  that before connecting a hosted model to client data.
- **Blind mode applies to the token's owner.** An assistant on a red or lead token sees unrevealed
  steps. Do not share its output with blue.
- **Writes are recorded as the token's owner.** Use a token per assistant, so one can be revoked
  without the others.

Each call is two lines in the server log with one `request_id`: the `POST /mcp` and the operation it
became.

## Troubleshooting

| Symptom | Cause |
|---|---|
| `401` on connect | The token is missing, expired or revoked, or its owner is disabled |
| `405` on `GET /mcp` | Expected: the server is stateless and has no stream to offer |
| `429` | Repeated bad tokens from this address; see [`docs/http.md`](http.md) |
| A tool is missing from the list | The token lacks its scope or is bound to an engagement, or the tool is withheld (above) |
| A tool answers `not_found` for something real | The owner is not a member of that engagement, the token is bound to another, or the step is unrevealed |

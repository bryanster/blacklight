package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/bryanster/blacklight/internal/authn"
	"github.com/bryanster/blacklight/internal/httpapi/apierr"
	"github.com/bryanster/blacklight/internal/mcpserver"
)

// MCPPath is where the Model Context Protocol endpoint is served. It is outside
// [BasePath] because it is not part of the API api/openapi.yaml describes: it is
// another way of calling it. See internal/mcpserver.
const MCPPath = "/mcp"

// requireServiceToken refuses anything that did not authenticate with a service
// token. A session cookie is not accepted, because a browser attaches one to a
// request some other site made — and this endpoint sits outside the CSRF check
// that is the answer to that everywhere else.
func requireServiceToken(responder *apierr.Responder) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := mcpCaller(r); !ok {
				w.Header().Set("WWW-Authenticate", "Bearer")
				responder.Write(w, r, apierr.Unauthenticated("the MCP endpoint takes a service token"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// mcpCaller describes the service token a request authenticated with, and is
// false for a request that did not authenticate with one.
func mcpCaller(r *http.Request) (mcpserver.Caller, bool) {
	ctx := r.Context()
	subject, ok := authn.SubjectFrom(ctx)
	if !ok || subject.TokenID == "" {
		return mcpserver.Caller{}, false
	}
	return mcpserver.Caller{
		Authorization:   r.Header.Get("Authorization"),
		UserID:          subject.UserID,
		Scopes:          subject.TokenScopes,
		EngagementBound: subject.TokenEngagementID != "",
		IP:              ClientIP(ctx),
		UserAgent:       r.UserAgent(),
		RequestID:       middleware.GetReqID(ctx),
	}, true
}

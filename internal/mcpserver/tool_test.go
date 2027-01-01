package mcpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/bryanster/blacklight/api"
)

func realTools(t *testing.T) map[string]*tool {
	t.Helper()
	doc, err := api.Load()
	if err != nil {
		t.Fatalf("loading the specification: %v", err)
	}
	tools, err := buildTools(doc, "/api/v1", exposed)
	if err != nil {
		t.Fatalf("building the tools: %v", err)
	}
	return tools
}

func TestEveryExposedOperationExists(t *testing.T) {
	t.Parallel()
	tools := realTools(t)
	for id := range exposed {
		if tools[id] == nil {
			t.Errorf("%s is exposed but the API has no such operation", id)
		}
	}
}

// TestNothingWithheldIsExposed holds the allowlist to the reasons written on it,
// so that adding a line there has to argue with this rather than slip past.
func TestNothingWithheldIsExposed(t *testing.T) {
	t.Parallel()

	doc, err := api.Load()
	if err != nil {
		t.Fatal(err)
	}
	requirements, err := api.Requirements(doc)
	if err != nil {
		t.Fatal(err)
	}
	withheld := map[string]string{
		"engagement.manage": "can turn blind mode off or close an engagement",
		"member.manage":     "changes who can see an engagement",
		"report.publish":    "puts a report in front of other people",
		"content.sync":      "replaces the shared library",
	}
	for id, does := range exposed {
		requirement := requirements[id]
		if requirement.Public {
			t.Errorf("%s is public; a tool for it is a way around the sign-in flow", id)
		}
		if requirement.Method == http.MethodDelete {
			t.Errorf("%s deletes", id)
		}
		if (requirement.Method == http.MethodGet) != (does == reads) {
			t.Errorf("%s is a %s but is declared with effect %d", id, requirement.Method, does)
		}
		if why, no := withheld[requirement.Action.String()]; no {
			t.Errorf("%s needs %s, which %s", id, requirement.Action, why)
		}
		for _, prefix := range []string{"user.", "token.", "session.", "settings.", "activity."} {
			if strings.HasPrefix(requirement.Action.String(), prefix) {
				t.Errorf("%s administers the installation (%s)", id, requirement.Action)
			}
		}
	}
	if _, ok := exposed["revealStep"]; ok {
		t.Error("revealStep cannot be undone")
	}
}

// TestEveryInputSchemaStandsAlone compiles each schema with a real validator. A
// reference left pointing into the OpenAPI document fails here.
func TestEveryInputSchemaStandsAlone(t *testing.T) {
	t.Parallel()

	total := 0
	for name, built := range realTools(t) {
		raw, ok := built.definition.InputSchema.(json.RawMessage)
		if !ok {
			t.Fatalf("%s: the schema is a %T", name, built.definition.InputSchema)
		}
		total += len(raw) + len(built.definition.Description)
		decoded, err := jsonschema.UnmarshalJSON(strings.NewReader(string(raw)))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		compiler := jsonschema.NewCompiler()
		compiler.DefaultDraft(jsonschema.Draft2020)
		if err := compiler.AddResource("tool.json", decoded); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := compiler.Compile("tool.json"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if strings.Contains(string(raw), "#/components/") {
			t.Errorf("%s still refers to the API document", name)
		}
	}
	t.Logf("%d tools, %d bytes of definitions", len(exposed), total)
}

func TestACallBecomesTheRequestItDescribes(t *testing.T) {
	t.Parallel()
	tools := realTools(t)

	request, err := tools["listFindings"].request(t.Context(),
		json.RawMessage(`{"engagementId":"0192f1a0-0000-7000-8000-00000000e001","status":"open","owner":null}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := request.URL.String(),
		"/api/v1/engagements/0192f1a0-0000-7000-8000-00000000e001/findings?status=open"; got != want {
		t.Errorf("URL = %s, want %s", got, want)
	}

	request, err = tools["createEngagement"].request(t.Context(), json.RawMessage(`{"body":{"name":"x"}}`))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(request.Body)
	if err != nil {
		t.Fatal(err)
	}
	if request.Method != http.MethodPost || string(body) != `{"name":"x"}` ||
		request.Header.Get("Content-Type") != "application/json" {
		t.Errorf("got %s %q %v", request.Method, body, request.Header)
	}
}

// TestAnArgumentCannotNameAnotherOperation is the fence around [pathValue].
func TestAnArgumentCannotNameAnotherOperation(t *testing.T) {
	t.Parallel()
	built := realTools(t)["getEngagement"]

	for _, id := range []string{"", ".", "..", "../users", "a/members", "a%2Fmembers", "a?b=c", "a#b", "a\\b", "a b", "a\n"} {
		arguments, err := json.Marshal(map[string]string{"engagementId": id})
		if err != nil {
			t.Fatal(err)
		}
		if request, err := built.request(t.Context(), arguments); err == nil {
			t.Errorf("%q was accepted and became %s", id, request.URL)
		}
	}
}

// TestABodylessToolDoesNotAskForABody: the hint would send the model round again
// with the argument that was just refused.
func TestABodylessToolDoesNotAskForABody(t *testing.T) {
	t.Parallel()
	_, err := realTools(t)["listEngagements"].request(t.Context(), json.RawMessage(`{"body":{}}`))
	if err == nil || err.Error() != "unknown argument(s): body" {
		t.Errorf("got %v", err)
	}
}

func TestBadArgumentsAreExplained(t *testing.T) {
	t.Parallel()
	tools := realTools(t)

	for name, test := range map[string]struct{ tool, arguments, want string }{
		"missing parameter": {"getEngagement", `{}`, "engagementId is required"},
		"missing body":      {"createEngagement", `{}`, "body is required"},
		"field beside body": {"createEngagement", `{"body":{},"name":"x"}`, `unknown argument(s): name; request body fields go inside "body"`},
		"not one value":     {"listEngagements", `{"status":["active"]}`, "want a single value"},
		"not an object":     {"listEngagements", `[]`, "not a JSON object"},
	} {
		_, err := tools[test.tool].request(t.Context(), json.RawMessage(test.arguments))
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got %v, want %q", name, err, test.want)
		}
	}
}

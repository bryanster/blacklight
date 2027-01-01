package mcpserver

// effect is what calling a tool does to the data, as far as a client deciding
// whether to ask its user first needs to know.
type effect int

const (
	// reads changes nothing.
	reads effect = iota
	// adds creates something and alters nothing that was there.
	adds
	// overwrites replaces values somebody may have entered.
	overwrites
)

// exposed is every operation an assistant is offered, by operationId.
//
// It is an allowlist, so an operation added to api/openapi.yaml is not a tool
// until somebody writes it here. Absence is not an authorization rule — the
// token could still call the operation over REST — it is a judgement about what
// should happen on the say-so of a model that has been reading text other people
// wrote. Left out on purpose:
//
//   - every delete;
//   - anything that changes who can see what: members, engagement status, blind
//     mode (which patchEngagement can turn off), revealing a step, publishing
//     and sharing reports;
//   - accounts, credentials, platform settings, the platform activity log, and
//     managing content sources;
//   - anything whose body or answer is not JSON: evidence files, PDFs, archives.
var exposed = map[string]effect{
	"getCurrentUser": reads,

	// Engagements and the workbook.
	"listEngagements":          reads,
	"getEngagement":            reads,
	"listEngagementActivity":   reads,
	"listEngagementMembers":    reads,
	"listScenarios":            reads,
	"getScenario":              reads,
	"listEngagementSteps":      reads,
	"listSteps":                reads,
	"getStep":                  reads,
	"listEngagementExecutions": reads,
	"getExecution":             reads,
	"listEvidenceByExecution":  reads,
	"getEvidence":              reads,
	"createEngagement":         adds,
	"createScenario":           adds,
	"patchScenario":            overwrites,
	"reorderScenarios":         overwrites,
	"importPlan":               adds,
	"createStep":               adds,
	"createStepFromTemplate":   adds,
	"patchStep":                overwrites,
	"reorderSteps":             overwrites,
	"patchRedExecution":        overwrites,
	"patchBlueDetection":       overwrites,

	// Comments and findings.
	"listComments":         reads,
	"listCommentRevisions": reads,
	"createComment":        adds,
	"patchComment":         overwrites,
	"listFindings":         reads,
	"getFinding":           reads,
	"createFinding":        adds,
	"patchFinding":         overwrites,
	"setFindingSteps":      overwrites,

	// Analytics.
	"getAnalyticsCoverage":       reads,
	"getAnalyticsDistribution":   reads,
	"getAnalyticsMttd":           reads,
	"getAnalyticsBurndown":       reads,
	"getAnalyticsCompare":        reads,
	"getAnalyticsNavigatorLayer": reads,

	// Report drafts. Publishing one is a person's decision.
	"listReports":         reads,
	"getReport":           reads,
	"listReportVersions":  reads,
	"getReportVersion":    reads,
	"listReportTemplates": reads,
	"getReportTemplate":   reads,
	"createReport":        adds,
	"patchReport":         overwrites,
	"putReportBlocks":     overwrites,
	"applyReportTemplate": overwrites,

	// The content library.
	"listContentSources":                    reads,
	"listContentAttackVersions":             reads,
	"getContentAttackTechniqueByExternalId": reads,
	"listContentTechniques":                 reads,
	"getContentTechnique":                   reads,
	"listContentTactics":                    reads,
	"getContentTactic":                      reads,
	"listContentMitigations":                reads,
	"getContentMitigation":                  reads,
	"listContentGroups":                     reads,
	"getContentGroup":                       reads,
	"listContentSoftware":                   reads,
	"getContentSoftware":                    reads,
	"listContentProcedureTemplates":         reads,
	"getContentProcedureTemplate":           reads,
	"listContentDetectionRules":             reads,
	"getContentDetectionRule":               reads,
	"listContentEmulationPlans":             reads,
	"getContentEmulationPlan":               reads,

	// Custom content.
	"listCustomProcedureTemplates":  reads,
	"getCustomProcedureTemplate":    reads,
	"createCustomProcedureTemplate": adds,
	"updateCustomProcedureTemplate": overwrites,
	"listCustomDetectionRules":      reads,
	"getCustomDetectionRule":        reads,
	"createCustomDetectionRule":     adds,
	"updateCustomDetectionRule":     overwrites,
	"listCustomNotes":               reads,
	"getCustomNote":                 reads,
	"createCustomNote":              adds,
	"updateCustomNote":              overwrites,
}

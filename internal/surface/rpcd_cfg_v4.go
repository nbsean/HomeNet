package surface

import (
	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

// v4 read-only reports (read ACL group). Both run through callCfg (bounded
// stdin, session stripping, whitelist, redact identity guard on output),
// write nothing and spawn nothing. Findings carry {code, severity, path}.

// cfgReportMethods is the fixed table of the v4 report methods (read only).
var cfgReportMethods = []cfgMethod{
	{name: "audit_v4", run: runAuditV4},
	{name: "render_report", run: runRenderReport, params: []paramSpec{{"task_id", kindString, false}}},
}

func runAuditV4(_ map[string]any) map[string]any {
	p := compiler.DefaultPaths()
	p.Recovering = cfgRecoveryPending(platform.LoadCLIEnv().BackupDir)
	return compiler.Audit(p)
}

func runRenderReport(p map[string]any) map[string]any {
	id, _ := p["task_id"].(string)
	return compiler.Report(compiler.DefaultPaths(), id)
}

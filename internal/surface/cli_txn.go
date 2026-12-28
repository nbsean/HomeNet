package surface

import (
	"context"
	"io"
	"os"
	"strings"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/runtime"
)

// Native CLI commands backed by txn/runtime (homenet:3242-3257). Exit codes
// follow §2.1.2: 0 / 1 / 2 / 3 / 130 / 143; the internal probe sub-phase
// codes 11/12 never leave txn (ruling C.1).

func cmdSync(c *cli, args []string) int {
	if len(args) > 0 {
		if len(args) == 1 && args[0] == "--public-plan" && !c.flags.dryRun {
			return cmdPublicPlan(c)
		}
		correct := len(args) == 3 && args[2] == "--correct"
		if (!correct && len(args) != 2) || args[0] != "--check-public" || len(args[1]) != 64 || c.flags.dryRun {
			return 1
		}
		opts := map[string]any{}
		if correct {
			// Keep the domain off argv. A preview fingerprint alone never grants
			// either consent, and arbitrary paths and source bytes are not accepted.
			b, err := io.ReadAll(io.LimitReader(os.Stdin, 6145))
			if err != nil || len(b) > 6144 {
				return 1
			}
			v, err := intent.DecodeJSON(b)
			obj, ok := v.(map[string]any)
			if err != nil || !ok || len(b) > 2048 && obj["exceptions"] == nil || !validParams(obj, []paramSpec{
				{"exceptions", kindArray, false}, {"exception", kindObject, false}, {"preserve", kindObject, false}, {"confirm", kindBool, true}, {"permission", kindBool, true}, {"order_permission", kindBool, false},
			}) || obj["exceptions"] == nil && obj["exception"] == nil && obj["preserve"] == nil || obj["confirm"] != true || obj["permission"] != true {
				return 1
			}
			opts = obj
		}
		opts["fingerprint"] = args[1]
		e := c.newEngine()
		defer e.Close()
		result := reviewWithCheck("", opts, e.CheckPublic)
		if result["state"] != "reviewable" || result["fingerprint"] != args[1] {
			c.err("候选预检未通过。请核对规则文件、本地缓存和复核指纹。")
			return 1
		}
		if correct {
			c.log("候选纠正已通过私有预检。仅本次检查有效，未保存、未应用，运行状态未核实。")
			return 0
		}
		if report, ok := result["comparison"].(compiler.PublicReport); ok && report.Permission {
			c.warn("变更涉及权限放宽，仍需另行确认")
		}
		c.log("候选域名文件预检通过，未授权、未应用。动态源、IP、运行库及个人引用未纳管，运行状态未核实。")
		return 0
	}
	e := c.newEngine()
	defer e.Close()
	ctx := runtime.WithCoreDigest(context.Background())
	code := e.Sync(ctx)
	if !c.flags.dryRun {
		envRefresh(ctx, c, false)
	}
	cliWarnCodes(c, e.WarnCodes)
	return code
}

func cmdApply(c *cli, args []string) int {
	window := len(args) > 0 && args[len(args)-1] == "--window"
	if window {
		args = args[:len(args)-1]
	}
	if len(args) != 2 || args[0] != "--generation" || !compiler.ValidGenerationID(args[1]) {
		c.err("用法: homenet apply --generation <id> [--window]")
		return 1
	}
	e := c.newEngine()
	defer e.Close()
	e.GenerationID, e.WindowConfirmed = args[1], window
	code := e.Apply(context.Background())
	cliWarnCodes(c, e.WarnCodes)
	return code
}

// cliWarnCodes (B1 carry-over e) prints the v4 generation's warn finding
// codes on one line, codes only (the same list as task_status
// warn_codes). Nothing is printed when there are none, or on the v3 path
// (nil), so v3 output stays byte-identical.
func cliWarnCodes(c *cli, codes []string) {
	if len(codes) > 0 {
		c.log("warn_codes: " + strings.Join(codes, ","))
	}
}

// cmdRollback is `rollback [backup_file]` (homenet:3245).
func cmdRollback(c *cli, args []string) int {
	e := c.newEngine()
	defer e.Close()
	if len(args) == 0 && cfgRecoveryPending(e.Env.BackupDir) {
		if rc, sealed := resumeSealed(e); sealed {
			return rc
		}
	}
	return e.Rollback(context.Background(), argOr(args, 0, ""))
}

// cmdProbe is `probe [cfg]` = probe_connectivity "${POS_ARGS[1]:-$TARGET_CFG}"
// outside apply (_HOMENET_IN_APPLY=0); failure is a bare exit 1 (set -e).
func cmdProbe(c *cli, args []string) int {
	e := c.newEngine()
	p := e.ProbeEnv(false)
	if _, ok := p.ProbeConnectivity(context.Background(), argOr(args, 0, compiler.ConfigPath(e.Env.ConfigDir))); !ok {
		return 1
	}
	return 0
}

// cmdTestLocateCfg is the hidden `__test_locate_cfg [in_apply] [cfg]`
// (homenet:3251-3257). in_apply defaults to "1"; like the Python helper only
// the literal "0" means "outside apply". Output format is byte-identical.
func cmdTestLocateCfg(c *cli, args []string) int {
	e := c.newEngine()
	p := e.ProbeEnv(false)
	inApply := argOr(args, 0, "1") != "0"
	id, errTok := runtime.Locate(context.Background(), p.Locate, inApply, argOr(args, 1, ""))
	if errTok != "" {
		c.stderr("err=" + errTok + "\n")
		return 1
	}
	c.stdout("pid=" + id.PID + "\tticks=" + id.Ticks + "\tcfg=" + id.Cfg + "\n")
	return 0
}

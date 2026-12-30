package surface

import (
	"github.com/nbsean/HomeNet/internal/platform"
)

// cliRoute is one row of the CLI routing table.
type cliRoute struct {
	name string
	run  func(c *cli, args []string) int
}

// cliRoutes is the §1.1 CLI routing table, read-only in production.
// Lookup is by exact name, in the order of the bash dispatcher (homenet:3239-3263).
var cliRoutes = []cliRoute{
	{"menu", cmdMenu},
	{"sync", cmdSync},
	{"apply", cmdApply},
	{"doctor", cmdDoctor},
	{"rollback", cmdRollback},
	{"probe", cmdProbe},
	{"intent", cmdIntent},
	{"secret", cmdSecret},
	{"adopt", cmdAdopt}, // v1.6.0 PR C
	{"inbound", cmdInbound},
	{"nezha", cmdNezha},
	{"vps", cmdVPS}, // T-C V2-5
	{"backup", cmdBackup},
	{"refresh", cmdRefresh}, // v2.0.0 data refresh
	{"cron", cmdCron},
	{"tidy", cmdTidy}, // v2.1.0 rule cleanup (CLI only)
	{"help", cmdHelp},
	{"-h", cmdHelp},
	{"--help", cmdHelp},
}

func lookupRoute(name string) (cliRoute, bool) {
	for _, r := range cliRoutes {
		if r.name == name {
			return r, true
		}
	}
	return cliRoute{}, false
}

// cliFlags is the parsed global flag set.
type cliFlags struct {
	dryRun, nonInteractive bool
	pos                    []string
}

// parseCLIFlags ports homenet:3229-3236: --dry-run / --non-interactive may
// appear anywhere and are removed; every other word is positional.
func parseCLIFlags(args []string) cliFlags {
	var f cliFlags
	for _, a := range args {
		switch a {
		case "--dry-run":
			f.dryRun = true
		case "--non-interactive":
			f.nonInteractive = true
		default:
			f.pos = append(f.pos, a)
		}
	}
	return f
}

// cliMain is the native CLI (blueprint §1.1 row 5). args excludes argv[0].
func cliMain(args []string) int {
	processMemory(64 << 20)
	platform.SetUmask077()
	f := parseCLIFlags(args)
	c := newCLI(f)
	defer c.flush()
	c.installSignals()
	name := ""
	if len(f.pos) > 0 {
		name = f.pos[0]
	}
	if name == "" {
		name = "menu" // bash ${POS_ARGS[0]:-menu}
	}
	r, ok := lookupRoute(name)
	if !ok {
		c.err("未知子命令: " + name + "（运行 ./homenet help 查看用法）")
		return 1
	}
	var rest []string
	if len(f.pos) > 1 {
		rest = f.pos[1:]
	}
	return r.run(c, rest)
}

func cmdHelp(c *cli, _ []string) int {
	c.stdout(cliUsage)
	return 0
}

// argOr is bash "${POS_ARGS[i]:-def}" on the post-command argument list.
func argOr(args []string, i int, def string) string {
	if i < len(args) && args[i] != "" {
		return args[i]
	}
	return def
}

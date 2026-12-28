package surface

import (
	"context"
	"os"
	"strconv"
	"strings"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
)

const menuText = "\n============================================\n" +
	"  HomeNet 运维入口 (homenet)\n" +
	"============================================\n" +
	"1) sync     编译意图并暂存代际（不改现网）\n" +
	"2) apply    按代际 ID 备份 -> 发布 -> 探活（失败自动回滚）\n" +
	"3) doctor   一键只读体检\n" +
	"4) rollback 恢复最近快照并重载 OpenClash\n" +
	"5) adopt    预览如何接管现有 OpenClash 配置（只读）\n" +
	"6) backup   快照列表\n" +
	"0) 退出\n"

// menuChoices maps a menu answer to the subcommand argv.
var menuChoices = map[string][]string{
	"1": {"sync"}, "2": {"apply"}, "3": {"doctor"}, "4": {"rollback"}, "5": {"adopt", "preview"}, "6": {"backup", "list"},
}

// menuSelf is the image re-executed for a menu item (bash "$0"); a package
// variable only so tests can point it at the test binary.
var menuSelf = os.Executable

// cmdMenu ports run_menu (homenet:3202-3237): each item runs in a child
// process (this binary + global flags), which inherits stdin; lineReader
// reads byte by byte so the child sees exactly the unread input. EOF or 0
// exits with the last non-zero item code.
func cmdMenu(c *cli, _ []string) int {
	last := 0
	for {
		c.stdout(menuText)
		c.prompt("请选择 [0-6]: ")
		ch, ok := c.stdin.readLine()
		if !ok || ch == "0" {
			return last
		}
		rc := 0
		if argv, known := menuChoices[ch]; known {
			if argv[0] == "apply" {
				if c.flags.nonInteractive || !stdinIsTTY() {
					c.err("非交互模式请使用 homenet apply --generation <id>")
					return 1
				}
				c.prompt("请输入 sync 返回的完整代际 ID（0 取消）：")
				id, ok := c.stdin.readLine()
				if ok && id == "0" {
					continue
				}
				if !ok || !compiler.ValidGenerationID(id) {
					c.err("未提供有效的代际 ID，未执行应用")
					return 1
				}
				argv = append(argv, "--generation", id)
			}
			rc = runMenuCmd(c, argv)
		} else {
			c.stdout("无效选项，请输入 0-6\n")
			rc = 1
		}
		if rc != 0 {
			last = rc
		}
	}
}

// runMenuCmd ports run_menu_cmd: `"$0" [--dry-run] [--non-interactive] cmd`,
// stdio inherited; failure warns with the child's exit code.
func runMenuCmd(c *cli, argv []string) int {
	var flags []string
	if c.flags.dryRun {
		flags = append(flags, "--dry-run")
	}
	if c.flags.nonInteractive {
		flags = append(flags, "--non-interactive")
	}
	self, err := menuSelf()
	rc := 127
	if err == nil {
		c.flush()
		rc, err = platform.RunForeground(context.Background(), self, append(flags, argv...))
		if err != nil {
			rc = 127
		}
	}
	if rc == 0 {
		return 0
	}
	c.warn("菜单操作 '" + strings.Join(argv, " ") + "' 执行失败（退出码: " + strconv.Itoa(rc) + "）")
	return rc
}

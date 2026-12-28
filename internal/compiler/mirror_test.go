// SPDX-License-Identifier: GPL-3.0-or-later

package compiler

import (
	"strings"
	"testing"
)

// v2.1.1: every built-in rule set is fetched from the jsDelivr mirror (reachable
// without a proxy), never from the GitHub raw host; custom sets keep their URL.
func TestBuiltinRuleSetsUseMirror(t *testing.T) {
	text := string(mustCompile(t, mustV4(t, fixtureDoc())).text)
	if strings.Contains(text, "raw.githubusercontent.com") {
		t.Fatal("built-in rule set still on the GitHub raw host")
	}
	// Six more catalog sources come from the default business layers.
	for _, name := range []string{"steam_cn", "apple-cn_domain", "apple-update_domain", "win-update_domain", "docker_domain", "discord_domain"} {
		src, ok := providerSource(name)
		if !ok || !strings.Contains(text, ruleProviderBase+src[1]+".mrs") {
			t.Fatal("missing mirrored provider", name)
		}
	}
	if n := strings.Count(text, `url: "`+ruleProviderBase); n != len(ruleProviders)+6 {
		t.Fatalf("mirror urls %d, built-in providers %d", n, len(ruleProviders)+6)
	}
	if !strings.HasPrefix(ruleProviderBase, "https://fastly.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@meta/") {
		t.Fatal(ruleProviderBase)
	}
}

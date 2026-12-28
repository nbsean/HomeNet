// SPDX-License-Identifier: GPL-3.0-or-later
package surface

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nbsean/HomeNet/internal/compiler"
	"github.com/nbsean/HomeNet/internal/platform"
	"github.com/nbsean/HomeNet/internal/runtime"
)

func TestControllerPipeCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var dst bytes.Buffer
	rc, err := (platform.ExecRunner{}).RunTo(ctx, "sh", []string{"-c", "echo $$; exec sleep 8"}, nil, &dst)
	id := strings.TrimSpace(dst.String())
	if _, parseErr := strconv.Atoi(id); parseErr != nil || err != context.DeadlineExceeded || rc != -1 {
		t.Fatal("controller pipe not cancelled")
	}
	if _, err := os.Stat("/proc/" + id); !os.IsNotExist(err) {
		t.Fatal("cancelled child survived wait")
	}
}

func TestEvidenceParallelReaders(t *testing.T) {
	p := compiler.Paths{RunDir: t.TempDir()}
	st := loadMedia(p, "g", "core")
	st.Events["AI"] = runtime.MediaEvent{At: 100, To: "REJECT"}
	st.Budgets["AI"] = runtime.MediaBudget{Seen: 100, Witness: 1, Since: 99}
	if !saveMedia(p, st) {
		t.Fatal("initial snapshot")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				v := loadMedia(p, "g", "core")
				if e := v.Events["AI"]; e.To != "REJECT" || e.At != v.Budgets["AI"].Seen {
					t.Error("reader observed a partial snapshot")
					return
				}
			}
		}()
	}
	for at := int64(101); at <= 120; at++ {
		st.Events["AI"] = runtime.MediaEvent{At: at, To: "REJECT"}
		st.Budgets["AI"] = runtime.MediaBudget{Seen: at, Witness: 1, Since: 99}
		if !saveMedia(p, st) {
			t.Error("publish snapshot")
		}
	}
	wg.Wait()
}

func TestEvidenceSummary(t *testing.T) {
	p := compiler.Paths{RunDir: t.TempDir()}
	st := loadMedia(p, "g", "c")
	st.Events["AI"] = runtime.MediaEvent{To: "REJECT", At: 50, Recheck: "landing"}
	st.Events["HQ_IP"] = runtime.MediaEvent{To: "PROXY", At: 50, Recheck: "timeout"}
	st.Events["STREAM"] = runtime.MediaEvent{To: "pool:p", At: 70, Retry: true}
	st.Fronts = map[string]runtime.MediaEvent{"front:a": {To: "pool:q", At: 50, Recheck: "front_timeout"}}
	st.Budgets["front:a"] = runtime.MediaBudget{Seen: 90}
	pins := map[string]string{}
	h := map[string]any{"pins": pins, "media": map[string][]string{"AI": {"REJECT"}, "HQ_IP": {"PROXY"}, "STREAM": {"pool:p"}}, "paths": map[string]string{"front:a": "pool:q"}}
	for _, at := range []int64{92, 100} {
		for _, k := range []string{"AI", "HQ_IP"} {
			st.Budgets[k] = runtime.MediaBudget{Witness: 987654, Since: 92, Seen: at}
		}
		if !saveMedia(p, st) {
			t.Fatal("snapshot")
		}
		st = loadMedia(p, "g", "c")
		x := evidenceSummary(st, h, at)
		b, _ := json.Marshal(x)
		if x["rejected"] != 1 || x["unknown"] != 1 || x["front_timeout"] != 1 || x["landing_failure"] != 1 ||
			x["confirmed"] != int((at-92)/8) || strings.Contains(string(b), "987654") {
			t.Fatal("misclassified or exposed evidence", x)
		}
	}
	st.Budgets["HQ_IP"] = runtime.MediaBudget{Witness: 987654, Since: 100, Seen: 100}
	for range 32 {
		x := evidenceSummary(st, h, 100)
		if x["confirmed"] != 1 || x["unconfirmed"] != 0 || x["landing_failure"] != 1 {
			t.Fatal("inconsistent shared confirmation", x)
		}
	}
	pins["AI"], pins["HQ_IP"] = "fixed", "stale"
	if x := evidenceSummary(st, h, 100); x["rejected"] != 0 || x["landing_failure"] != 0 {
		t.Fatal("reported inactive selection")
	}
	if x := evidenceSummary(st, h, 220); len(x) != 0 {
		t.Fatal("retained stale evidence")
	}
	st.Watch.Cooldown = time.Now().Unix() + 80
	st.Watch.Paths = map[string]runtime.FlowSample{"AI": {At: 100, Signal: "failed", Window: [3]int64{86, 90, 99}}}
	if !saveMedia(p, st) {
		t.Fatal("snapshot")
	}
	if v := loadMedia(p, "g", "new"); v.Watch.CoreUntil <= time.Now().Unix() || v.Watch.Cooldown != st.Watch.Cooldown || len(v.Watch.Paths) != 0 || len(v.Budgets) != 0 {
		t.Fatal("core restart reused evidence or reset line cooldown")
	}
	if v := loadMedia(p, "other", "c"); len(v.Watch.Paths) != 0 || len(v.Budgets) != 0 {
		t.Fatal("reused evidence across generations")
	}
	for i := range 20 {
		st.Budgets[strings.Repeat(string(rune('a'+i)), 16)] = runtime.MediaBudget{Due: 120, Tried: 2, Witness: ^uint64(0), Since: 100}
	}
	st.Watch.Incident = strings.Repeat("z", 4096)
	if !saveMedia(p, st) {
		t.Fatal("could not shed diagnostic details")
	}
	fi, err := os.Stat(mediaFile(p))
	if err != nil || fi.Size() > 4096 || fi.Mode().Perm() != 0600 {
		t.Fatal("invalid snapshot")
	}
	got := loadMedia(p, "g", "c")
	if len(got.Budgets) != len(st.Budgets) || !got.Events["STREAM"].Retry || got.Watch.Cooldown != st.Watch.Cooldown || got.Budgets["AI"].Witness != 0 {
		t.Fatal("lost protected state or retained optional evidence")
	}
}

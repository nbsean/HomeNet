// SPDX-License-Identifier: GPL-3.0-or-later
package runtime

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	gort "runtime"
	"strconv"
	"strings"
	"testing"
)

func TestFilteredTable(t *testing.T) {
	idx, _ := dependencyFixture()
	const head = `{"proxies":{"a":{"ignored":{"items":[1,2]}},"b":{"type":"other"},"X":{"alive":true},"P":{"now":"X","all":["X","Y"]}}}`
	want := ReviewHealth(idx, []byte(head))
	for size := 1; size <= len(head); size++ {
		f := ControllerTable{Index: &idx, Limit: len(head) + 4}
		data := []byte(head + "\n200")
		for len(data) > 0 {
			n := min(size, len(data))
			f.Write(data[:n])
			data = data[n:]
		}
		raw, ok := bytes.CutSuffix(f.Bytes(), []byte("\n200"))
		if !ok || bytes.Contains(raw, []byte("ignored")) || !reflect.DeepEqual(FilteredHealth(idx, raw), want) {
			t.Fatal("split", size)
		}
		f.Write([]byte("x"))
		if f.Bytes() != nil {
			t.Fatal("accepted oversize response")
		}
	}
	for _, b := range []string{head[:len(head)-1], strings.Replace(head, "1,2", "1,", 1), strings.Replace(head, "1,2", "1 2", 1), head + "x"} {
		f := ControllerTable{Index: &idx, Limit: 1024}
		f.Write([]byte(b))
		if FilteredHealth(idx, f.Bytes()) != nil {
			t.Fatal("accepted invalid response")
		}
	}
	for _, n := range []int{100, 1040, 32769} {
		raw := []byte(`{"connections":[{"metadata":{"network":"tcp","processPath":"` + strings.Repeat("x", n) + `","type":"app"}}]}` + "\n503")
		f := ControllerTable{Limit: len(raw)}
		for i := range raw {
			f.Write(raw[i : i+1])
		}
		b, ok := bytes.CutSuffix(f.Bytes(), []byte("\n503"))
		if !ok || !json.Valid(b) || bytes.Contains(b, []byte("xxx")) || (len(b) > 32768) != (len(raw)-4 > 32768) {
			t.Fatal("status, body or wire class changed")
		}
	}
}

func TestControllerRetention(t *testing.T) {
	idx, _ := dependencyFixture()
	raw := []byte(`{"proxies":{` + strings.Repeat(`"x":{"alive":true,"history":[{"delay":1}]},`, 2048) + `"X":{"alive":true}}}`)
	var rows []string
	for i := range 160 {
		rows = append(rows, flowJSON(strconv.Itoa(i), "A", 100, 1024))
	}
	data := []byte(`{"connections":[` + strings.Join(rows, ",") + `]}`)
	work := func() {
		var v flowTable
		if ReviewHealth(idx, raw) == nil || !v.decode(data) || len(v.Connections) != len(rows) {
			t.Fatal("incomplete table")
		}
	}
	sample := func() (int64, int, int) {
		gort.GC()
		gort.GC()
		var m gort.MemStats
		gort.ReadMemStats(&m)
		fd, _ := os.ReadDir("/proc/self/fd")
		return int64(m.HeapAlloc), gort.NumGoroutine(), len(fd)
	}
	work()
	h, g, f := sample()
	for range 4 {
		for range 50 {
			work()
		}
		h1, g1, f1 := sample()
		t.Log("heap, goroutines, fds", h1-h, g1-g, f1-f)
		if h1-h > 2<<20 || g1-g > 2 || f1-f > 2 {
			t.Fatal("resource growth after table reads")
		}
	}
}

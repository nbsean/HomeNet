// SPDX-License-Identifier: GPL-3.0-or-later
package txn

import (
	"bytes"
	"os"
)

// Advisory only. Never launch a core to identify it or change admission.
func packedCore(path string) bool {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var header [4096]byte
	n, _ := f.Read(header[:])
	return bytes.HasPrefix(header[:n], []byte("\x7fELF")) && bytes.Contains(header[:n], []byte("UPX!"))
}

func (e *Engine) packedHint() string {
	if !packedCore(e.Env.CoreBin) {
		return ""
	}
	return "。UPX 压缩内核单次启动可能占用约 60 MiB，运行期间难以回收。低内存路由器建议在 OpenClash 中换用标准未压缩内核"
}

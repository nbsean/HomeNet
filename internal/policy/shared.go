package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// Map keys are sorted by encoding/json. The reader validates decoded
// values, including Unicode line separators, independently of escaping.
func encodeManifest(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	return buf.Bytes(), err
}

func isFileNoLink(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.Mode().IsRegular()
}

func copyTo(dst *os.File, src *os.File) (int64, error) {
	buf := make([]byte, 65536)
	var total int64
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := fsWrite(dst, buf[:n]); werr != nil {
				return total, werr
			}
			total += int64(n)
		}
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}

func atomicSymlink(target, linkPath string) error {
	if err := ensureParent(linkPath); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d.%s", linkPath, os.Getpid(), randHex(4))
	if lexists(tmp) {
		_ = fsRemove(tmp)
	}
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := fsRename(tmp, linkPath); err != nil {
		_ = fsRemove(tmp)
		return err
	}
	return nil
}

func atomicRestoreFromBackup(bakPath, dstPath string, mode os.FileMode, tag string) error {
	if bakPath == "" || !isFileNoLink(bakPath) {
		return fmt.Errorf("缺少恢复副本 %s", bakPath)
	}
	tmp := fmt.Sprintf("%s.%s.%d.%s", dstPath, tag, os.Getpid(), randHex(4))
	src, err := fsOpen(bakPath)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := fsOpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := copyTo(dst, src); err != nil {
		dst.Close()
		_ = fsRemove(tmp)
		return err
	}
	dst.Sync()
	dst.Close()
	if err := fsChmod(tmp, mode); err != nil { // D-e
		_ = fsRemove(tmp)
		return err
	}
	if err := fsRename(tmp, dstPath); err != nil {
		_ = fsRemove(tmp)
		return err
	}
	return nil
}

func fileIsFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

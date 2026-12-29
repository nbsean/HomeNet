// Package redact implements the blueprint §2.4 redaction contract (R1–R6).
// It is pure string processing: no I/O, no subprocesses, no allocations beyond
// the returned string. Field mode redacts a single value; line mode (log_tail)
// is out of scope for G1.
package redact

import (
	"io"
	"regexp"
	"strings"
	"sync"
)

const Redacted = "[REDACTED]"

// Short-lived RPCs that never emit a log or parse a sensitive field
// need no redaction automata. Both entry points share one initialization.
var (
	rePrivateKey, reR2, reR3, reR4                         *regexp.Regexp
	reR5gh, reR5pat, reR5auth, reUUID                      *regexp.Regexp
	reNZP, reBearer, reScheme, reNZPAny, reBegin, reBearSp *regexp.Regexp
)

var prepareRules = sync.OnceFunc(func() {
	rePrivateKey = regexp.MustCompile(`(?i)PRIVATE KEY`)
	reR2 = regexp.MustCompile(`(?i)https?://[^\s"<>]+`)
	reR3 = regexp.MustCompile(`(?i)(vless|vmess|trojan|ssr|ss|hysteria2|hysteria|tuic|anytls|naive(?:\+(?:https|quic))?)://[^\s"<>]+`)
	reR4 = regexp.MustCompile(`(?i)("?(?:secret|username|ca_pem|password|passwd|token|uuid|private[_-]key|controller_secret|short[_-]id|public[_-]key|psk|auth[_-]str|obfs[_-]password)"?\s*[:=]\s*)(?:"(?:[^"\\]|\\.)*"|'[^']*'|[^\s",}]*)`)
	reR5gh = regexp.MustCompile(`(?i)gh[pousr]_[A-Za-z0-9]{20,}`)
	reR5pat = regexp.MustCompile(`(?i)github_pat_[A-Za-z0-9_]{20,}`)
	reR5auth = regexp.MustCompile(`(?i)authorization:\s*\S+.*`)
	reUUID = regexp.MustCompile(`[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}`)
	// v4 additions: panel access tokens and bare bearer credentials.
	reNZP = regexp.MustCompile(`nzp_[A-Za-z0-9_-]{8,}`)
	reBearer = regexp.MustCompile(`(?i)bearer\s+\S+`)
	// reScheme is the zero-sensitive gate: any URL or proxy URI scheme.
	reScheme = regexp.MustCompile(`(?i)(https?|vless|vmess|trojan|ssr|ss|hysteria2|hysteria|tuic|anytls|naive(?:\+(?:https|quic))?)://`)
	// Bracket the final literal so the ELF string pool cannot join this
	// expression to an adjacent word and resemble an actual token.
	reNZPAny = regexp.MustCompile(`(?i)nzp[_]`)
	reBegin = regexp.MustCompile(`(?i)-----BEGIN`)
	reBearSp = regexp.MustCompile(`(?i)bearer\s`)
})

// Every rule requires an ASCII delimiter. Case folding cannot supply
// punctuation, and Go's \s only includes space, tab, CR, LF and FF.
func possibleMarker(s string) bool {
	if !strings.ContainsAny(s, ":=_ \t\n\f\r") {
		return strings.Contains(s, "-----") || len(s) >= 36 && strings.Contains(s, "-")
	}
	// Short ISO timestamps cannot contain a UUID. Every other rule
	// requires letters outside this alphabet, including BEGIN and PSK.
	if len(s) < 36 && strings.Contains(s, ":") {
		for i := 0; i < len(s); i++ {
			c := s[i]
			if (c < '0' || c > '9') && !strings.ContainsRune("TZ:+-.", rune(c)) {
				return true
			}
		}
		return false
	}
	return true
}

// Sensitive reports whether s carries anything that must never be stored in
// a plain configuration document: a URL or proxy URI (R2/R3), a UUID (R6),
// a panel token prefix, a PEM block or a bearer credential.
func Sensitive(s string) bool {
	if !possibleMarker(s) {
		return false
	}
	prepareRules()
	return strings.Contains(s, "://") && (reScheme.MatchString(s) || reR2.MatchString(s) || reR3.MatchString(s)) ||
		len(s) >= 36 && strings.Contains(s, "-") && reUUID.MatchString(s) ||
		strings.Contains(s, "_") && reNZPAny.MatchString(s) ||
		strings.Contains(s, "-----") && reBegin.MatchString(s) ||
		strings.ContainsAny(s, " \t\n\f\r") && reBearSp.MatchString(s)
}

// Redact applies R1–R6 in order to a single field value. The rules are applied
// case-insensitively as required by §2.4.
func Redact(s string) string {
	if !possibleMarker(s) {
		return s
	}
	prepareRules()
	// R1: a private key block redacts the whole value.
	if strings.Contains(s, " ") && rePrivateKey.MatchString(s) || strings.Contains(s, "-----") && reBegin.MatchString(s) {
		return Redacted
	}
	// R2 / R3: URL and proxy-scheme URIs.
	if strings.Contains(s, "://") {
		s = reR2.ReplaceAllString(s, Redacted)
	}
	if strings.Contains(s, "://") {
		s = reR3.ReplaceAllString(s, Redacted)
	}
	// R4: secret-like field assignments keep the field, redact the value.
	if strings.ContainsAny(s, ":=") && reR4.MatchString(s) {
		s = reR4.ReplaceAllString(s, "${1}"+Redacted)
	}
	// R5: GitHub / fine-grained PAT tokens and Authorization headers.
	if len(s) >= 24 && strings.Contains(s, "_") && reR5gh.MatchString(s) {
		s = reR5gh.ReplaceAllString(s, Redacted)
	}
	if len(s) >= 31 && strings.Contains(s, "_") && reR5pat.MatchString(s) {
		s = reR5pat.ReplaceAllString(s, Redacted)
	}
	if strings.Contains(s, ":") && reR5auth.MatchString(s) {
		s = reR5auth.ReplaceAllString(s, Redacted)
	}
	if strings.Contains(s, "nzp_") {
		s = reNZP.ReplaceAllString(s, Redacted)
	}
	if strings.ContainsAny(s, " \t\n\f\r") && reBearer.MatchString(s) {
		s = reBearer.ReplaceAllString(s, Redacted)
	}
	// R6: any surviving UUID redacts the whole value.
	if len(s) >= 36 && strings.Contains(s, "-") && reUUID.MatchString(s) {
		return Redacted
	}
	return s
}

// String is the frozen §2.5 field-mode entry point (identical to Redact).
func String(s string) string { return Redact(s) }

// Line is the frozen §2.5 line mode used for task logs (I4/I5): CR/LF are
// removed first, then R1–R6 run on the whole line; R1 and R6 replace the
// entire line with [REDACTED].
func Line(s string) string { return Redact(StripCRLF(s)) }

// maxPendingLine bounds the buffered partial line of NewWriter. Bytes past
// it are dropped up to the next newline (never split and emitted), so a
// secret can never be cut into two separately-redacted halves.
const maxPendingLine = 4096

type lineWriter struct {
	w       io.Writer
	buf     []byte
	discard bool
	pem     bool
}

// NewWriter returns a writer that redacts line by line (Line) before
// forwarding each complete line plus "\n" to w. The concrete value also has
// Flush() error, which emits a trailing partial line.
func NewWriter(w io.Writer) io.Writer { return &lineWriter{w: w} }

func (l *lineWriter) Write(p []byte) (int, error) {
	for _, c := range p {
		if c == '\n' {
			if err := l.emit(); err != nil {
				return 0, err
			}
			continue
		}
		if l.discard {
			continue
		}
		if len(l.buf) >= maxPendingLine {
			l.buf = append(l.buf, "...[truncated]"...)
			l.discard = true
			continue
		}
		l.buf = append(l.buf, c)
	}
	return len(p), nil
}

func (l *lineWriter) emit() error {
	raw := string(l.buf)
	line := Line(raw)
	if l.pem || strings.Contains(raw, "-----BEGIN ") {
		line = Redacted
		l.pem = !strings.Contains(raw, "-----END ")
	}
	l.buf, l.discard = l.buf[:0], false
	_, err := io.WriteString(l.w, line+"\n")
	return err
}

// Flush emits a pending partial line, if any.
func (l *lineWriter) Flush() error {
	if len(l.buf) == 0 {
		return nil
	}
	return l.emit()
}

// StripCRLF removes carriage returns and newlines so they never reach the JSON
// encoder as raw control bytes.
func StripCRLF(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return s
}

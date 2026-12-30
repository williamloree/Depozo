package ci

import (
	"bytes"
	"io"
	"slices"
	"strings"
)

// maskWriter hides secrets. It holds back unfinished lines so that a secret cut in two is still seen.
type maskWriter struct {
	w       io.Writer
	secrets []string
	buf     []byte
	left    int
}

func newMask(w io.Writer, values []string, limit int) *maskWriter {
	m := &maskWriter{w: w, left: limit}
	for _, v := range values {
		for l := range strings.Lines(v) {
			if l = strings.TrimSpace(l); len(l) >= 4 { // shorter values would hide half the log
				m.secrets = append(m.secrets, l)
			}
		}
	}
	slices.SortFunc(m.secrets, func(a, b string) int { return len(b) - len(a) })
	return m
}

const longLine = 64 << 10

func (m *maskWriter) Write(p []byte) (int, error) {
	m.buf = append(m.buf, p...)
	if i := bytes.LastIndexByte(m.buf, '\n'); i >= 0 {
		m.emit(i + 1)
	} else if len(m.buf) > longLine {
		m.emit(len(m.buf))
	}
	return len(p), nil
}

func (m *maskWriter) emit(n int) {
	s := string(m.buf[:n])
	m.buf = append(m.buf[:0], m.buf[n:]...)
	for _, v := range m.secrets {
		s = strings.ReplaceAll(s, v, "***")
	}
	if m.left <= 0 {
		return
	}
	if len(s) > m.left {
		s = s[:m.left] + "\n[log truncated]\n"
		m.left = 0
	} else {
		m.left -= len(s)
	}
	io.WriteString(m.w, s)
}

func (m *maskWriter) Flush() { m.emit(len(m.buf)) }

package multimgmt

// Whether a replica's tw-mgmt crashed. This file has no build tag, so its
// unit test runs without Docker (go test ./e2e/multimgmt/); the harness
// (harness_test.go) calls mmCrashed whenever a replica's process ends.

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"syscall"
	"testing"
)

// The excerpt of a crash report: at most mmCrashLines lines from the first
// line of the runtime's report, or the last mmTailLines lines of the log,
// and at most mmCrashBytes bytes either way.
const (
	mmCrashLines = 16
	mmTailLines  = 5
	mmCrashBytes = 2 << 10
)

// mmCrashed reports whether a tw-mgmt process crashed, from its part of the
// replica log and the signal that killed it (0 if it exited), with an
// excerpt for the report. A crash is either of:
//   - a Go runtime crash: a line that starts "panic: " or "fatal error: ",
//     or the runtime's report of a fatal signal, which starts with the
//     signal's name ("SIGSEGV: segmentation violation", "SIGABRT: abort")
//     and exits 2;
//   - death by a signal other than SIGKILL and SIGTERM, the two the harness
//     stops replicas with.
//
// The excerpt starts at the runtime's first line, or for a signal death
// without one is the end of the log. An error exit (exit status 1 after
// "tw-mgmt: store: …", as in #1065) is not a crash.
func mmCrashed(sig syscall.Signal, log io.Reader) (bool, string) {
	var report, tail []string
	br := bufio.NewReader(log)
	for len(report) < mmCrashLines {
		line, err := br.ReadString('\n')
		if line = strings.TrimSuffix(line, "\n"); line != "" || err == nil {
			switch {
			case len(report) > 0 || mmCrashLine(line):
				report = append(report, line)
			case len(tail) < mmTailLines:
				tail = append(tail, line)
			default:
				tail = append(tail[1:], line)
			}
		}
		if err != nil {
			break
		}
	}
	switch {
	case len(report) > 0:
		return true, mmExcerpt(report)
	case sig != 0 && sig != syscall.SIGKILL && sig != syscall.SIGTERM:
		return true, mmExcerpt(tail)
	}
	return false, ""
}

// mmCrashLine reports whether line starts the Go runtime's report of a
// crash. The runtime writes it straight to stderr, so it starts the line;
// tw-mgmt's own log lines start with "time=" and a recovered panic's with a
// timestamp.
func mmCrashLine(line string) bool {
	if strings.HasPrefix(line, "panic: ") || strings.HasPrefix(line, "fatal error: ") {
		return true
	}
	name, _, ok := strings.Cut(line, ": ")
	return ok && len(name) > len("SIG") && strings.HasPrefix(name, "SIG") &&
		strings.Trim(name[len("SIG"):], "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") == ""
}

// mmExcerpt joins lines up to mmCrashBytes bytes, cutting the first line if
// it alone is longer.
func mmExcerpt(lines []string) string {
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			if b.Len()+1+len(l) > mmCrashBytes {
				break
			}
			b.WriteByte('\n')
		}
		if len(l) > mmCrashBytes-b.Len() {
			l = strings.ToValidUTF8(l[:mmCrashBytes-b.Len()], "")
		}
		b.WriteString(l)
	}
	return b.String()
}

// TestMMCrashed: a Go panic, a fatal error, the runtime's report of a
// fatal signal and death by a signal the harness doesn't send are crashes;
// an error exit, SIGKILL, SIGTERM and a panic that a log line only mentions
// are not. The excerpt starts at the runtime's report and stays bounded.
func TestMMCrashed(t *testing.T) {
	const serving = "=== start 2026-12-13T17:41:20.944066Z\n" +
		"time=2026-12-13T09:41:21.225-08:00 level=INFO msg=serving listener=unix\n"
	var frames strings.Builder
	for i := range 40 {
		fmt.Fprintf(&frames, "github.com/rosskukulinski/tailworks/mgmt.(*Service).step%d(...)\n\tmgmt/service.go:%d +0x1c\n", i, 100+i)
	}
	for _, tc := range []struct {
		name    string
		sig     syscall.Signal
		log     string
		crashed bool
		excerpt []string // the excerpt starts with the first and contains the rest
	}{
		{"panic", 0, serving + "panic: runtime error: invalid memory address or nil pointer dereference\n" +
			"[signal SIGSEGV: segmentation violation code=0x2 addr=0x0 pc=0x1029c2f1c]\n\ngoroutine 87 [running]:\n" + frames.String(),
			true, []string{"panic: runtime error: invalid memory address", "goroutine 87 [running]:", "step0"}},
		{"fatal error", 0, serving + "fatal error: concurrent map writes\n\ngoroutine 12 [running]:\n" + frames.String(),
			true, []string{"fatal error: concurrent map writes", "goroutine 12 [running]:"}},
		{"runtime report of SIGABRT", 0, serving + "SIGABRT: abort\nPC=0x18830b50c m=0 sigcode=0\n\ngoroutine 0 [idle]:\n" + frames.String(),
			true, []string{"SIGABRT: abort", "PC=0x18830b50c"}},
		{"killed by SIGSEGV", syscall.SIGSEGV, serving + "time=2026-12-13T09:41:22.001-08:00 level=INFO msg=minted\n",
			true, []string{"=== start", "msg=minted"}},
		{"error exit", 0, "=== start 2026-12-13T17:41:20.499536Z\n" +
			"tw-mgmt: store: failed to connect to `user=postgres database=postgres`: read: connection reset by peer\n",
			false, nil},
		{"SIGKILL", syscall.SIGKILL, serving + "time=2026-12-13T09:41:22.001-08:00 level=INFO msg=minted\n", false, nil},
		{"SIGTERM", syscall.SIGTERM, serving, false, nil},
		{"panic in a log line", 0, serving + `time=2026-12-13T09:41:22.001-08:00 level=ERROR msg="handler panic: boom"` + "\n" +
			"2026/12/13 09:51:10 http: panic serving 127.0.0.1:50436: boom\ngoroutine 9 [running]:\n", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			crashed, excerpt := mmCrashed(tc.sig, strings.NewReader(tc.log))
			if crashed != tc.crashed {
				t.Fatalf("crashed = %v, want %v (excerpt %q)", crashed, tc.crashed, excerpt)
			}
			if !crashed {
				return
			}
			if !strings.HasPrefix(excerpt, tc.excerpt[0]) {
				t.Errorf("the excerpt should start with %q:\n%s", tc.excerpt[0], excerpt)
			}
			for _, want := range tc.excerpt[1:] {
				if !strings.Contains(excerpt, want) {
					t.Errorf("the excerpt should contain %q:\n%s", want, excerpt)
				}
			}
			if n := strings.Count(excerpt, "\n") + 1; len(excerpt) > mmCrashBytes || n > mmCrashLines {
				t.Errorf("the excerpt is %d bytes and %d lines; at most %d and %d", len(excerpt), n, mmCrashBytes, mmCrashLines)
			}
		})
	}
	// One very long line: the excerpt is cut to mmCrashBytes.
	long := "panic: " + strings.Repeat("x", 3*mmCrashBytes)
	if crashed, excerpt := mmCrashed(0, strings.NewReader(long+"\ngoroutine 1 [running]:\n")); !crashed || len(excerpt) != mmCrashBytes {
		t.Errorf("a %d-byte panic line: crashed=%v, excerpt %d bytes; want a crash and %d bytes", len(long), crashed, len(excerpt), mmCrashBytes)
	}
}

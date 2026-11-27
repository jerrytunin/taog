package scanner

import (
	"bytes"
	"context"
	"os/exec"
	"time"
)

const (
	defaultRunnerTimeout   = 30 * time.Second
	defaultRunnerMaxOutput = 4 << 20 // 4 MiB
)

// boundedBuffer is an io.Writer that keeps at most max bytes and silently
// discards the rest (while reporting full writes so the child never blocks).
type boundedBuffer struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remain := b.max - b.buf.Len()
	if remain <= 0 {
		if n > 0 {
			b.truncated = true
		}
		return n, nil
	}
	if len(p) > remain {
		p = p[:remain]
		b.truncated = true
	}
	b.buf.Write(p)
	return n, nil
}

// OSCmdRunner runs real OS commands with a timeout and bounded output.
type OSCmdRunner struct {
	Timeout        time.Duration // default 30s
	MaxOutputBytes int           // default 4 MiB, applied to stdout and stderr each
}

// LookPath resolves an executable on PATH.
func (r *OSCmdRunner) LookPath(file string) (string, error) {
	return exec.LookPath(file)
}

// Run executes name with args, returning bounded stdout/stderr.
func (r *OSCmdRunner) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = defaultRunnerTimeout
	}
	maxOut := r.MaxOutputBytes
	if maxOut <= 0 {
		maxOut = defaultRunnerMaxOutput
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	stdout := &boundedBuffer{max: maxOut}
	stderr := &boundedBuffer{max: maxOut}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return stdout.buf.Bytes(), stderr.buf.Bytes(), err
}

var _ CmdRunner = (*OSCmdRunner)(nil)

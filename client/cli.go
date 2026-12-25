package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Each entry fixes both the executable and its arguments on the device.
type programList map[string][]string

type process struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	messages chan object
	stop     chan struct{}
	exited   chan struct{}
}

func (programs programList) open(_ context.Context, _ string, p object) (channel, error) {
	argv := programs[p["program"].(string)]
	if len(argv) == 0 || !filepath.IsAbs(argv[0]) {
		return nil, errors.New("program not authorized or missing absolute executable path")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "PLATFORM_TOKEN=") && !strings.HasPrefix(v, "EXTENSION_TOKENS=") && !strings.HasPrefix(v, "CLI_PROGRAMS=") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	proc := &process{cmd, stdin, make(chan object, 32), make(chan struct{}), make(chan struct{})}
	var readers sync.WaitGroup
	for stream, pipe := range map[string]io.ReadCloser{"stdout": stdout, "stderr": stderr} {
		readers.Add(1)
		go func() {
			defer readers.Done()
			proc.readStream(stream, pipe)
		}()
	}
	go func() {
		readers.Wait()
		cmd.Wait()
		close(proc.messages)
		close(proc.exited)
	}()
	return proc, nil
}

func (p *process) readStream(stream string, pipe io.Reader) {
	reader := bufio.NewReader(pipe)
	for {
		// Read available text without waiting for a newline or splitting UTF-8.
		var text strings.Builder
		for {
			r, _, err := reader.ReadRune()
			if err != nil {
				break
			}
			text.WriteRune(r)
			if reader.Buffered() == 0 || r == '\n' {
				break
			}
		}
		if text.Len() == 0 {
			return
		}
		select {
		case p.messages <- object{"stream": stream, "text": text.String()}:
		case <-p.stop:
			return
		}
	}
}

func (p *process) invoke(ctx context.Context, _, op string, params object) (any, error) {
	if op == "write" {
		_, err := io.WriteString(p.stdin, params["text"].(string))
		return nil, err
	}
	if ms, _ := params["timeoutMs"].(float64); ms > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(ms)*time.Millisecond)
		defer cancel()
	}
	select {
	case msg, ok := <-p.messages:
		if !ok {
			return nil, io.EOF
		}
		return msg, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.stop:
		return nil, io.ErrClosedPipe
	}
}

func (p *process) close() error {
	close(p.stop)
	p.stdin.Close()
	p.cmd.Process.Kill()
	<-p.exited
	return nil
}

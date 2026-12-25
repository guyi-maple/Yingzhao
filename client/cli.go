package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Validate the wire representation without looking up or starting the executable.
func cliArgs(p object) ([]string, error) {
	values, ok := p["argv"].([]any)
	if !ok || len(values) == 0 || len(p) != 1 {
		return nil, invalidList
	}
	argv := make([]string, len(values))
	for i, v := range values {
		arg, ok := v.(string)
		if !ok || strings.ContainsAny(arg, "\x00\r\n") {
			return nil, invalidList
		}
		argv[i] = arg
	}
	name := argv[0]
	if strings.TrimSpace(name) == "" || (!filepath.IsAbs(name) && (filepath.Base(name) != name || name == "." || name == "..")) {
		return nil, invalidList
	}
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(name)), ".exe") {
	case "sh", "bash", "dash", "zsh", "ksh", "csh", "tcsh", "fish", "cmd", "powershell", "pwsh":
		return nil, invalidList
	}
	return argv, nil
}

func runCLI(ctx context.Context, p object) (object, error) {
	argv, err := cliArgs(p)
	if err != nil {
		return nil, err
	}
	// Resolve PATH only at open. Never execute a relative PATH match or parse shell text.
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("relative executable path")
	}
	cmd := exec.CommandContext(ctx, path, argv[1:]...)
	cmd.Args[0] = argv[0]
	cmd.Env = []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "PLATFORM_TOKEN=") && !strings.HasPrefix(v, "EXTENSION_TOKENS=") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	// A nil Stdin supplies EOF. Run drains both pipes concurrently and reaps the child.
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || !exit.Exited()) {
		return nil, err
	}
	return object{"stdout": stdout.String(), "stderr": stderr.String(), "exitCode": cmd.ProcessState.ExitCode()}, nil
}

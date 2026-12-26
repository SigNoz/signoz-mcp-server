package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const runMainEnv = "SIGNOZ_MCP_TEST_RUN_MAIN"

// Reuse the test binary so runMain can observe the CLI's real exit code.
func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runMain(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(envWithoutServerConfig(), runMainEnv+"=1")
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("run main %v: %v", args, err)
		}
		code = exitErr.ExitCode()
	}
	return code, out.String(), errOut.String()
}

func envWithoutServerConfig() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "SIGNOZ_") || strings.HasPrefix(name, "MCP_") || name == "TRANSPORT_MODE" || name == "LOG_LEVEL" {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func TestVersionFlag_PrintsVersionAndExitsWithoutConfig(t *testing.T) {
	// Test binaries are built without the release ldflags, so the version is "dev".
	for _, arg := range []string{"--version", "-v"} {
		t.Run(arg, func(t *testing.T) {
			code, stdout, stderr := runMain(t, arg)

			if code != 0 || stdout != "signoz-mcp-server version dev\n" || stderr != "" {
				t.Fatalf("%s must print the version to stdout and exit 0 before loading config;\n"+
					"got exit %d, stdout %q, stderr %q.\n"+
					"Check that the root command sets Version and only Run loads config.",
					arg, code, stdout, stderr)
			}
		})
	}
}

func TestUnrecognizedArgs_StartServerAsBefore(t *testing.T) {
	for _, args := range [][]string{
		{"--", "--version"},
		{"--unknown-flag"},
		{"serve"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, stdout, stderr := runMain(t, args...)

			if code == 0 || stdout != "" || !strings.Contains(stderr, "Configuration validation failed") {
				t.Fatalf("%q must be ignored so startup reaches config validation and fails on missing config;\n"+
					"got exit %d, stdout %q, stderr %q.\n"+
					"Check the root command's Args and FParseErrWhitelist.",
					args, code, stdout, stderr)
			}
		})
	}
}

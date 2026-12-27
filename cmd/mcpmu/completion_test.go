package main

import (
	"slices"
	"strings"
	"testing"
)

func TestCLI_NamespaceCompletions(t *testing.T) {
	t.Parallel()
	path := setupTestConfig(t)
	mustCLI(t, path, "namespace", "add", "review")
	levels := []string{"off", "low", "medium", "high", "max"}
	for _, tc := range []struct {
		args string
		want []string
	}{
		{"serve --namespace", []string{"review"}},
		{"serve --log-level", []string{"debug", "info", "warn", "error"}},
		{"serve --compress", levels},
		{"ns preview", []string{"review"}},
		{"ns preview review --compress", levels},
		{"namespace set-compression", []string{"review"}},
		{"namespace set-compression review", levels},
		{"namespace set-deny-default review", []string{"true", "false", "deny", "allow"}},
	} {
		args := append([]string{"__complete"}, strings.Fields(tc.args)...)
		out, stderr, err := runCLI(testBinary, path, append(args, "")...)
		if err != nil || !slices.Equal(strings.Fields(out), append(tc.want, ":4")) {
			t.Errorf("%s: got %q, want %v with no file completion, err=%v %s", tc.args, out, tc.want, err, stderr)
		}
	}
}

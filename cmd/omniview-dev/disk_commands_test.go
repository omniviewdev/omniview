package main

import (
	"bytes"
	"strings"
	"testing"
)

// runDisk runs a disk command in an empty home directory.
func runDisk(t *testing.T, args ...string) (int, string) {
	t.Helper()
	// An inherited GOCACHE would lead the build cache provider to real data.
	t.Setenv("GOCACHE", "")
	var out, diagnostics bytes.Buffer
	code := run(append([]string{"disk"}, args...), &out, &diagnostics)
	return code, out.String() + diagnostics.String()
}

func TestDiskRefusesWithoutScanningOrChanging(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, test := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"status", "--json"}, exitInvalid, `"no_snapshot"`},
		{[]string{"prune", "--item", "x:/y", "--apply", "--json"}, exitInvalid, `"no_snapshot"`},
		{[]string{"prune", "--auto", "--apply", "--json"}, exitInvalid, `"auto_prune_disabled"`},
		{[]string{"prune", "--area", "nope", "--apply", "--json"}, exitUsage, `"usage"`},
		{[]string{"policy", "set", "autoPrune=true", "cacheMaxAgeHours=1"}, exitInvalid, "cacheMaxAgeHours"},
		{[]string{"policy", "set", "nope=1"}, exitUsage, "unknown policy key"},
	} {
		if code, output := runDisk(t, test.args...); code != test.code || !strings.Contains(output, test.want) {
			t.Errorf("%v: exit %d, output %s", test.args, code, output)
		}
	}
	// A rejected set must not save the values that came before the bad one.
	if _, output := runDisk(t, "policy", "--json"); !strings.Contains(output, `"autoPrune":false`) {
		t.Errorf("policy changed: %s", output)
	}
}

func TestDiskPolicySetReadsSizes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if code, output := runDisk(t, "policy", "set", "cacheMaxBytes=100GB", "lowSpaceBytes=2GiB"); code != 0 {
		t.Fatalf("exit %d: %s", code, output)
	}
	_, output := runDisk(t, "policy", "--json")
	for _, want := range []string{`"cacheMaxBytes":100000000000`, `"lowSpaceBytes":2147483648`} {
		if !strings.Contains(output, want) {
			t.Errorf("policy lacks %s: %s", want, output)
		}
	}
	for _, size := range []string{"", "GB", "-1GB", "1XB", "NaN", "1e30TB"} {
		if code, refusal := runDisk(t, "policy", "set", "cacheMaxBytes="+size); code != exitInvalid {
			t.Errorf("%q: exit %d: %s", size, code, refusal)
		}
	}
}

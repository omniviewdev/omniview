package perfemulate

import (
	"testing"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/machineclass"
)

// useProfile makes Active read value as a development build does.
func useProfile(t *testing.T, value string) {
	t.Helper()
	saved := Active
	Active = func() (Profile, bool) { return Parse(value, true) }
	t.Cleanup(func() { Active = saved })
}

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		value string
		dev   bool
		want  string
	}{
		{"low", true, "low"},
		{"mid", true, "mid"},
		{"low", false, ""},
		{"mid", false, ""},
		{"", true, ""},
		{"high", true, ""},
		{"LOW", true, ""},
	} {
		p, ok := Parse(tc.value, tc.dev)
		if ok != (tc.want != "") || p.Name != tc.want {
			t.Errorf("Parse(%q, dev=%v) = %q, %v; want %q", tc.value, tc.dev, p.Name, ok, tc.want)
		}
	}
}

func TestProfilesScoreToTheirTier(t *testing.T) {
	host := machineclass.Info{LogicalCPUs: 32, TotalMemBytes: 128 * gib, OS: "linux", Arch: "amd64"}
	for name, p := range profiles {
		got := p.Apply(host)
		if tier := got.PerfTier(); tier != name {
			t.Errorf("profile %s reports tier %s (%s, %s)", name, tier, got.CPUClass(), got.MemClass())
		}
		if got.OS != host.OS || got.Arch != host.Arch {
			t.Errorf("profile %s changed the OS or architecture", name)
		}
	}
}

func TestWithPluginEnvironment(t *testing.T) {
	useProfile(t, "low")
	got := WithPluginEnvironment([]string{"A=1", "GOMAXPROCS=16", "GOMAXPROCSX=2"})
	want := []string{"A=1", "GOMAXPROCSX=2", "GOMAXPROCS=2"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestWithPluginEnvironmentWithoutProfile(t *testing.T) {
	useProfile(t, "")
	in := []string{"GOMAXPROCS=16"}
	if got := WithPluginEnvironment(in); len(got) != 1 || got[0] != "GOMAXPROCS=16" {
		t.Fatalf("got %v", got)
	}
}

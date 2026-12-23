package agenttask

import (
	"slices"
	"testing"
)

func TestPorts(t *testing.T) {
	any := func(int) bool { return true }
	full := Store{"r": nil}
	for p := firstPort; p <= lastPort; p += PortCount {
		full["r"] = append(full["r"], Task{Port: p})
	}
	for name, tc := range map[string]struct {
		store Store
		free  func(int) bool
		want  int
	}{
		"the first task":             {nil, any, 20000},
		"tasks without ports":        {Store{"r": {{ID: "old"}}}, any, 20000},
		"after another repository's": {Store{"r": {{Port: 20000}}, "s": {{Port: 20010}}}, any, 20020},
		"a removed task's":           {Store{"r": {{Port: 20010}}}, any, 20000},
		"one port of it in use":      {nil, func(p int) bool { return p != 20009 }, 20010},
		"none free":                  {nil, func(int) bool { return false }, 0},
		"all given away":             {full, any, 0},
	} {
		if got := tc.store.Ports(tc.free); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}

func TestTaskEnv(t *testing.T) {
	with := Task{ID: "0123456789abcdef", Port: 20010}
	if got, want := with.Env(), []string{"FLINT_TASK_ID=0123456789abcdef", "FLINT_PORT=20010", "FLINT_PORT_LAST=20019"}; !slices.Equal(got, want) {
		t.Errorf("env %v, want %v", got, want)
	}
	if with.PortRange() != "20010-20019" {
		t.Errorf("range %q", with.PortRange())
	}
	without := Task{ID: "0123456789abcdef"}
	if got := without.Env(); len(got) != 1 || without.PortRange() != "" || without.LastPort() != 0 {
		t.Errorf("a task without ports: %v, %q", got, without.PortRange())
	}
}

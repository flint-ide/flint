package agenttask

import (
	"fmt"
	"strconv"
)

// Every task gets PortCount consecutive TCP ports of its own, so the servers
// two agents start do not fight over one. The blocks lie below the ranges
// the systems hand out by themselves (Linux from 32768, macOS and Windows
// from 49152), so a block stays free while the task lives.
const (
	PortCount = 10
	firstPort = 20000
	lastPort  = 31999
)

// Ports gives the lowest block of ports that no task of s has and that free
// confirms, port by port; 0 when there is none (the task then has no ports).
func (s Store) Ports(free func(port int) bool) int {
	taken := map[int]bool{}
	for _, tasks := range s {
		for _, t := range tasks {
			taken[t.Port] = true
		}
	}
	for first := firstPort; first+PortCount-1 <= lastPort; first += PortCount {
		if taken[first] {
			continue
		}
		ok := true
		for p := first; ok && p < first+PortCount; p++ {
			ok = free(p)
		}
		if ok {
			return first
		}
	}
	return 0
}

// LastPort is the last port of the task's block, 0 when it has none.
func (t Task) LastPort() int {
	if t.Port == 0 {
		return 0
	}
	return t.Port + PortCount - 1
}

// PortRange is the task's block for people ("20010-20019"), "" for none.
func (t Task) PortRange() string {
	if t.Port == 0 {
		return ""
	}
	return fmt.Sprintf("%d-%d", t.Port, t.LastPort())
}

// Env are the variables (NAME=value) that tell a process of the task which
// task it works for and which ports are the task's: FLINT_TASK_ID,
// FLINT_PORT (the first) and FLINT_PORT_LAST.
func (t Task) Env() []string {
	env := []string{"FLINT_TASK_ID=" + t.ID}
	if t.Port != 0 {
		env = append(env, "FLINT_PORT="+strconv.Itoa(t.Port), "FLINT_PORT_LAST="+strconv.Itoa(t.LastPort()))
	}
	return env
}

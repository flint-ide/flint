package sandbox

import (
	"slices"
	"strings"
	"testing"
)

// A script step's private temporary folder, network levels, Unix sockets and
// pseudo-terminals (docs/design/script-sandbox.md).

// tmpConfigMachine is linuxMachine with Flint's folder under /tmp, as when
// FLINT_CONFIG_DIR points there, and a step's private folder next to it.
var tmpConfigMachine = func() machine {
	m := machine{dirs: map[string][]string{}, links: linuxMachine.links}
	for dir, names := range linuxMachine.dirs {
		m.dirs[dir] = names
	}
	m.dirs["/tmp"] = []string{"flint-config", "flint-step-1", "x"}
	m.dirs["/tmp/flint-config"] = []string{"settings.json"}
	m.dirs["/tmp/flint-step-1"] = []string{}
	return m
}()

func TestBuildScriptPrivateTemp(t *testing.T) {
	tests := []struct {
		name      string
		m         machine
		change    func(r *ScriptRequest)
		write     []string
		readTmp   []string
		noteParts []string
		err       string
	}{
		{name: "the private folder is written, before the shared ones",
			m:      tmpConfigMachine,
			change: func(r *ScriptRequest) { r.PrivateTemp = "/tmp/flint-step-1" },
			write:  []string{"/home/me/code/app.worktrees/fix", "/tmp/flint-step-1", "/tmp", "/dev/tty"}},
		{name: "with Flint's folder under /tmp, /tmp is not granted but the private folder is, and the rest of /tmp is readable",
			m: tmpConfigMachine,
			change: func(r *ScriptRequest) {
				r.ConfigDir = "/tmp/flint-config"
				r.PrivateTemp = "/tmp/flint-step-1"
			},
			write:     []string{"/home/me/code/app.worktrees/fix", "/tmp/flint-step-1", "/dev/tty"},
			readTmp:   []string{"/tmp/x"},
			noteParts: []string{"the temporary folder /tmp is not granted: it contains /tmp/flint-config"}},
		{name: "a private folder inside Flint's folder is an error",
			m: tmpConfigMachine,
			change: func(r *ScriptRequest) {
				r.ConfigDir = "/tmp"
				r.PrivateTemp = "/tmp/flint-step-1"
			},
			err: "FLINT_CONFIG_DIR"},
		{name: "a missing private folder is an error",
			m:      linuxMachine,
			change: func(r *ScriptRequest) { r.PrivateTemp = "/tmp/flint-step-gone" },
			err:    "doesn't exist"},
		{name: "a relative private folder is an error",
			m:      linuxMachine,
			change: func(r *ScriptRequest) { r.PrivateTemp = "tmp" },
			err:    "not an absolute path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := BuildScript(scriptRequest(tt.m, tt.change))
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("err = %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(p.Write, tt.write) {
				t.Errorf("Write = %v, want %v", p.Write, tt.write)
			}
			var tmp []string
			for _, r := range p.Read {
				if within("/tmp", r) {
					tmp = append(tmp, r)
				}
			}
			if !slices.Equal(tmp, tt.readTmp) {
				t.Errorf("readable in /tmp: %v, want %v", tmp, tt.readTmp)
			}
			if tt.readTmp != nil && (containsPath(p.Read, "/tmp/flint-config") || containsPath(p.Write, "/tmp/flint-config")) {
				t.Error("Flint's folder is granted")
			}
			notes := strings.Join(p.Notes, "\n")
			for _, part := range tt.noteParts {
				if !strings.Contains(notes, part) {
					t.Errorf("notes lack %q:\n%s", part, notes)
				}
			}
			if len(tt.noteParts) == 0 && notes != "" {
				t.Errorf("unexpected notes:\n%s", notes)
			}
		})
	}
}

func TestBuildScriptLevels(t *testing.T) {
	tests := []struct {
		name                                      string
		network, loopback, sockets, terminals     bool
		wantNet, wantLoop, wantSockets, wantTerms bool
	}{
		{name: "off"},
		{name: "loopback", loopback: true, wantLoop: true},
		{name: "loopback with Unix sockets and terminals", loopback: true, sockets: true, terminals: true, wantLoop: true, wantSockets: true, wantTerms: true},
		{name: "Unix sockets alone", sockets: true, wantSockets: true},
		{name: "on implies Unix sockets", network: true, wantNet: true, wantSockets: true},
		{name: "on wins over loopback", network: true, loopback: true, wantNet: true, wantSockets: true},
	}
	for _, tt := range tests {
		p, err := BuildScript(scriptRequest(linuxMachine, func(r *ScriptRequest) {
			r.Network, r.Loopback, r.LocalSockets, r.Terminals = tt.network, tt.loopback, tt.sockets, tt.terminals
		}))
		if err != nil {
			t.Fatal(err)
		}
		if p.Network != tt.wantNet || p.Loopback != tt.wantLoop || p.LocalSockets != tt.wantSockets || p.Terminals != tt.wantTerms {
			t.Errorf("%s: Network %v Loopback %v LocalSockets %v Terminals %v", tt.name, p.Network, p.Loopback, p.LocalSockets, p.Terminals)
		}
	}
}

func TestLinuxRulesNetworkLevels(t *testing.T) {
	base, err := BuildScript(scriptRequest(linuxMachine, nil))
	if err != nil {
		t.Fatal(err)
	}
	tcp := netBindTCP | netConnectTCP
	inet := []uint32{afInet, afInet6, afNetlink}
	tests := []struct {
		name     string
		change   func(p *Policy)
		abi      int
		private  bool
		net      uint64
		filter   bool
		families []uint32
		scoped   uint64
	}{
		{"off", nil, 7, false, tcp, true, nil, scopeSignal | scopeAbstractUnix},
		{"off with Unix sockets", func(p *Policy) { p.LocalSockets = true }, 7, false, tcp, true, []uint32{afUnix}, scopeSignal | scopeAbstractUnix},
		{"loopback", func(p *Policy) { p.Loopback = true }, 7, true, 0, true, inet, scopeSignal | scopeAbstractUnix},
		{"loopback with Unix sockets", func(p *Policy) { p.Loopback, p.LocalSockets = true, true }, 7, true, 0, true, append(slices.Clone(inet), afUnix), scopeSignal | scopeAbstractUnix},
		{"loopback on an old kernel", func(p *Policy) { p.Loopback = true }, 3, true, 0, true, inet, 0},
		{"on", func(p *Policy) { p.Network, p.LocalSockets = true, true }, 7, false, 0, false, nil, scopeSignal | scopeAbstractUnix},
		{"on wins over loopback", func(p *Policy) { p.Network, p.LocalSockets, p.Loopback = true, true, true }, 7, false, 0, false, nil, scopeSignal | scopeAbstractUnix},
	}
	for _, tt := range tests {
		p := base
		if tt.change != nil {
			tt.change(&p)
		}
		r := p.LinuxRules(tt.abi, true)
		if r.PrivateNetwork != tt.private || r.HandledNet != tt.net || r.SocketFilter != tt.filter || !slices.Equal(r.SocketFamilies, tt.families) || r.Scoped != tt.scoped {
			t.Errorf("%s: private %v net %#x filter %v %v scoped %#x", tt.name, r.PrivateNetwork, r.HandledNet, r.SocketFilter, r.SocketFamilies, r.Scoped)
		}
	}
}

func TestLinuxRulesTerminals(t *testing.T) {
	p, err := BuildScript(scriptRequest(linuxMachine, nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, dev := range linuxTerminals {
		if _, ok := rule(p.LinuxRules(7, true), dev); ok {
			t.Errorf("%s is granted without Terminals", dev)
		}
	}
	p.Terminals = true
	for abi, want := range map[int]uint64{
		7: fsReadFile | fsWriteFile | fsIoctlDev,
		4: fsReadFile | fsWriteFile,
	} {
		r := p.LinuxRules(abi, true)
		for _, dev := range linuxTerminals {
			if got, ok := rule(r, dev); !ok || got != want {
				t.Errorf("ABI %d: %s access %#x (rule %v), want %#x", abi, dev, got, ok, want)
			}
		}
	}
}

func TestDarwinProfileLevels(t *testing.T) {
	base := Policy{GOOS: "darwin", ExtensionDir: "/Users/me/w", Write: []string{"/Users/me/w"}, ExecAny: true}
	tests := []struct {
		name         string
		change       func(p *Policy)
		has, hasNone []string
	}{
		{"off", nil, []string{"(deny network*)\n"}, []string{"localhost", "unix-socket", "/dev/ptmx"}},
		{"loopback", func(p *Policy) { p.Loopback = true },
			[]string{darwinLoopback}, []string{"unix-socket"}},
		{"loopback with Unix sockets", func(p *Policy) { p.Loopback, p.LocalSockets = true, true },
			[]string{darwinLoopback + darwinLocalSockets}, nil},
		{"on", func(p *Policy) { p.Network, p.LocalSockets = true, true }, nil, []string{"(deny network*)", "localhost"}},
		{"off with Unix sockets: no network, Unix sockets allowed", func(p *Policy) { p.LocalSockets = true },
			[]string{"(deny network*)\n" + darwinLocalSockets}, []string{"localhost"}},
		{"terminals", func(p *Policy) { p.Terminals = true }, []string{darwinTerminals, "(deny network*)"}, nil},
	}
	for _, tt := range tests {
		p := base
		if tt.change != nil {
			tt.change(&p)
		}
		s, err := p.DarwinProfile()
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range tt.has {
			if !strings.Contains(s, part) {
				t.Errorf("%s: profile lacks %q:\n%s", tt.name, part, s)
			}
		}
		for _, part := range tt.hasNone {
			if strings.Contains(s, part) {
				t.Errorf("%s: profile has %q:\n%s", tt.name, part, s)
			}
		}
	}
	if !strings.Contains(darwinLoopback, `(local ip "localhost:*")`) || !strings.Contains(darwinLoopback, `(remote ip "localhost:*")`) {
		t.Errorf("loopback rules: %s", darwinLoopback)
	}
}

func TestExplain(t *testing.T) {
	off := Policy{
		Write:     []string{"/home/me/w", "/tmp/flint-step-1", "/home/me/.cache/go-build", "/dev/tty"},
		Protected: []string{"/home/me/.config/flint", "/home/me/.ssh"},
	}
	with := func(change func(p *Policy)) Policy {
		p := off
		change(&p)
		return p
	}
	loopback := with(func(p *Policy) { p.Loopback = true })
	tests := []struct {
		name   string
		p      Policy
		output string
		want   []Cause
	}{
		{"Go pty", off, "--- FAIL: TestPty\n    pty_test.go:12: open /dev/ptmx: permission denied\n", []Cause{{Kind: CauseTerminal}}},
		{"Python pty", off, "OSError: out of pty devices", []Cause{{Kind: CauseTerminal}}},
		{"pty with terminals on is no cause", with(func(p *Policy) { p.Terminals = true }), "open /dev/ptmx: permission denied", nil},
		{"Go httptest without network", off, "panic: httptest: failed to listen on a port: listen tcp6 [::1]:0: socket: permission denied", []Cause{{Kind: CauseSocket}}},
		{"Landlock's TCP rules without seccomp", off, "listen tcp 127.0.0.1:0: bind: permission denied", []Cause{{Kind: CauseSocket}}},
		{"Node listen", off, "Error: listen EACCES: permission denied 127.0.0.1:3000", []Cause{{Kind: CauseSocket}}},
		{"socket with loopback is no socket cause", loopback, "listen tcp 127.0.0.1:0: socket: permission denied", nil},
		{"Go unix socket", loopback, "dial unix /run/user/1000/docker.sock: socket: permission denied", []Cause{{Kind: CauseUnixSocket}}},
		{"unix socket allowed is no cause", with(func(p *Policy) { p.LocalSockets = true }), "dial unix /x.sock: socket: permission denied", nil},
		{"network past the loopback", loopback, "dial tcp 93.184.216.34:443: connect: network is unreachable", []Cause{{Kind: CauseNetwork}}},
		{"name resolution", loopback, "Get \"https://proxy.golang.org/x\": dial tcp: lookup proxy.golang.org: no such host", []Cause{{Kind: CauseNetwork}}},
		{"npm", loopback, "npm ERR! request to https://registry.npmjs.org/x failed, reason: getaddrinfo EAI_AGAIN registry.npmjs.org", []Cause{{Kind: CauseNetwork}}},
		{"refused on the loopback is the test's own", loopback, "dial tcp 127.0.0.1:5432: connect: connection refused", nil},
		{"refused elsewhere", loopback, "dial tcp 10.0.0.5:5432: connect: connection refused", []Cause{{Kind: CauseNetwork}}},
		{"unreachable without loopback is no network cause", off, "connect: network is unreachable", nil},
		{"Go write outside", off, "go: creating work dir: mkdir /var/cache/x: permission denied", []Cause{{Kind: CauseWrite, Path: "/var/cache/x"}}},
		{"Python write outside", off, "PermissionError: [Errno 13] Permission denied: '/home/me/.local/lib/x'", []Cause{{Kind: CauseWrite, Path: "/home/me/.local/lib/x"}}},
		{"Node write outside", off, "Error: EACCES: permission denied, mkdir '/home/me/.npm/_cacache'", []Cause{{Kind: CauseWrite, Path: "/home/me/.npm/_cacache"}}},
		{"coreutils write outside", off, "touch: cannot touch '/home/me/x': Permission denied", []Cause{{Kind: CauseWrite, Path: "/home/me/x"}}},
		{"BSD touch write outside (macOS)", off, "touch: /home/me/x: Operation not permitted", []Cause{{Kind: CauseWrite, Path: "/home/me/x"}}},
		{"BSD mkdir with a space in the path", off, "mkdir: /home/me/my dir: Permission denied", []Cause{{Kind: CauseWrite, Path: "/home/me/my dir"}}},
		{"BSD form inside the worktree is no cause", off, "touch: /home/me/w/x: Operation not permitted", nil},
		{"write inside a writable folder is no cause", off, "open /home/me/.cache/go-build/ab/x: permission denied\nopen /tmp/flint-step-1/y: permission denied", nil},
		{"protected, not write", off, "open /home/me/.ssh/id_ed25519: permission denied", []Cause{{Kind: CauseProtected, Path: "/home/me/.ssh/id_ed25519"}}},
		{"Flint's folder", off, "open /home/me/.config/flint/settings.json: permission denied", []Cause{{Kind: CauseProtected, Path: "/home/me/.config/flint/settings.json"}}},
		{"each once, at most three, first seen first", off, strings.Join([]string{
			"open /dev/ptmx: permission denied",
			"open /dev/ptmx: permission denied",
			"listen tcp 127.0.0.1:0: socket: permission denied",
			"mkdir /a/b: permission denied",
			"mkdir /c/d: permission denied",
		}, "\n"), []Cause{{Kind: CauseTerminal}, {Kind: CauseSocket}, {Kind: CauseWrite, Path: "/a/b"}}},
		{"a line that only mentions a socket", off, "ok  \tflint/internal/socket\t0.2s\nPASS: unix socket test", nil},
		{"nothing refused", off, "FAIL: expected 2, got 3", nil},
	}
	for _, tt := range tests {
		if got := Explain(tt.p, tt.output); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

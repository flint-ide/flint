package main

import (
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"

	as "flint/internal/agentsession"
	"flint/internal/egress"
	"flint/internal/redact"
)

// The egress proxy of a confined chat with agentTasks.sandboxNetwork
// "allowlist" (docs/design/agent-network.md): one per chat, listening on
// 127.0.0.1, closed when the chat ends or fails to start. Every refusal is
// logged, announced in the chat (the first of each host) and kept for the
// workflow step's log (drain).

// Bounds, security constants: announced hosts and logged refusals per chat
// (then one count per host), and refusals kept before the chat has an id.
const (
	maxAnnouncedHosts = 20
	maxLoggedRefusals = 100
	maxEarlyRefusals  = 20
	maxDrainedHosts   = 50
)

// proxyVars are the variables that tell a confined agent where its way out is;
// they are not the enforcement (the namespace or the profile is).
var proxyVars = []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"}

// chatEgress is a chat's proxy and what became of its refusals.
type chatEgress struct {
	proxy *egress.Proxy
	port  int
	say   func(chat, text string) // puts a notice in the chat

	mu       sync.Mutex
	chat     string
	early    []egress.Refusal
	counts   map[string]int
	order    []string
	announce int // hosts announced
	more     bool
	logged   int
	drained  []string
	closed   bool
}

// newChatEgress starts a proxy for rules on 127.0.0.1. say may be nil.
func newChatEgress(rules egress.Rules, say func(chat, text string)) (*chatEgress, error) {
	e := &chatEgress{say: say, counts: map[string]int{}}
	e.proxy = egress.New(egress.Options{Rules: rules, Refused: e.refused})
	port, err := e.proxy.Listen("127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("the sandbox's network proxy cannot listen: %w", err)
	}
	e.port = port
	return e, nil
}

// refusalKey names what was refused: host, with the port unless 443; plain
// HTTP apart.
func refusalKey(r egress.Refusal) string {
	switch {
	case r.Plain:
		return "http://" + r.Host
	case r.Port == 0 || r.Port == 443:
		return r.Host
	}
	return r.Host + ":" + strconv.Itoa(r.Port)
}

// refusalHost is what a user adds to the setting for the refusal.
func refusalHost(r egress.Refusal) string {
	if r.Plain || r.Port == 0 || r.Port == 443 {
		return r.Host
	}
	return r.Host + ":" + strconv.Itoa(r.Port)
}

func (e *chatEgress) refused(r egress.Refusal) {
	r.Host = cutRefusal(r.Host)
	key := refusalKey(r)
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	n := e.counts[key] + 1
	e.counts[key] = n
	logIt := e.logged < maxLoggedRefusals
	if logIt {
		e.logged++
	}
	chat := e.chat
	if n == 1 {
		e.order = append(e.order, key)
	}
	if len(e.drained) < maxDrainedHosts && !slices.Contains(e.drained, key) {
		e.drained = append(e.drained, key)
	}
	var text string
	if n == 1 {
		switch {
		case chat == "":
			if len(e.early) < maxEarlyRefusals {
				e.early = append(e.early, r)
			}
		case e.announce < maxAnnouncedHosts:
			e.announce++
			text = refusalNotice(r)
		case !e.more:
			e.more = true
			text = "The sandbox refused more connections: see the log for the hosts."
		}
	}
	e.mu.Unlock()
	if logIt {
		slog.Warn("agent sandbox: refused a connection", "chat", chat, "host", r.Host, "port", r.Port, "reason", r.Reason)
	}
	if text != "" && e.say != nil {
		e.say(chat, text)
	}
}

// cutRefusal bounds a host a client sent before it is logged or shown.
func cutRefusal(s string) string {
	s = redact.Secrets(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s))
	if len(s) > 100 {
		s = s[:100] + "…"
	}
	return s
}

// refusalNotice is the chat's message for the first refusal of a host.
func refusalNotice(r egress.Refusal) string {
	const where = "in Settings ▸ Agents ▸ Agent tasks; it applies to chats started or resumed afterwards"
	if r.Plain {
		return fmt.Sprintf("The sandbox refused a plain-HTTP request to `%s`: only HTTPS goes through it.", r.Host)
	}
	target := hostPort(r)
	if r.Reason != egress.ReasonNotListed {
		return fmt.Sprintf("The sandbox refused a connection to `%s` (%s).", target, r.Reason)
	}
	return fmt.Sprintf("The sandbox refused a connection to `%s` (%s). If the agent needs it, add `%s` under “Hosts a confined agent may reach” (agentTasks.sandboxAllowedHosts) %s.",
		target, r.Reason, refusalHost(r), where)
}

func hostPort(r egress.Refusal) string {
	if r.Port == 0 {
		return r.Host
	}
	return r.Host + ":" + strconv.Itoa(r.Port)
}

// bind gives the proxy the chat's id and announces what was refused before
// it had one.
func (e *chatEgress) bindChat(chat string) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.chat = chat
	early := e.early
	e.early = nil
	var texts []string
	for _, r := range early {
		if e.announce < maxAnnouncedHosts {
			e.announce++
			texts = append(texts, refusalNotice(r))
		}
	}
	e.mu.Unlock()
	if e.say != nil {
		for _, t := range texts {
			e.say(chat, t)
		}
	}
}

// drain returns the hosts refused since the last call.
func (e *chatEgress) drain() []string {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.drained
	e.drained = nil
	return out
}

// close stops the proxy; with more refusals than were logged one by one, it
// logs each host's count.
func (e *chatEgress) close() {
	if e == nil {
		return
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	overflow := e.logged >= maxLoggedRefusals
	chat, order, counts := e.chat, slices.Clone(e.order), cloneCounts(e.counts)
	e.mu.Unlock()
	e.proxy.Close()
	if overflow {
		for _, k := range order {
			slog.Warn("agent sandbox: refused connections", "chat", chat, "host", k, "count", counts[k])
		}
	}
}

func cloneCounts(m map[string]int) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// networkHosts are the rules of a chat on engine: the driver's hosts, then
// the user's, and the driver's variables.
func (a *App) networkHosts(engine string, user []string) (egress.Rules, []string, []string, error) {
	var hosts, env []string
	if a.agentMgr != nil {
		if nh, ok := a.agentMgr.Driver(engine).(as.NetworkHosts); ok {
			hosts, env = nh.SandboxNetwork()
		}
	}
	rules, err := egress.ParseRules(append(slices.Clone(hosts), user...))
	if err != nil {
		return nil, nil, nil, err
	}
	shown := make([]string, len(rules))
	for i, r := range rules {
		shown[i] = r.String()
	}
	return rules, shown, env, nil
}

// proxyEnvironment sets what a confined agent needs to find the proxy, after
// Flint's own environment so that these win, and removes ALL_PROXY.
func proxyEnvironment(env []string, port int, extra []string) []string {
	url := "http://127.0.0.1:" + strconv.Itoa(port)
	for _, k := range proxyVars {
		env = as.SetEnv(env, k, url)
	}
	for _, k := range []string{"NO_PROXY", "no_proxy"} {
		env = as.SetEnv(env, k, "127.0.0.1,localhost,::1")
	}
	env = as.SetEnv(env, "NODE_USE_ENV_PROXY", "1")
	env = slices.DeleteFunc(env, func(kv string) bool {
		return strings.HasPrefix(kv, "ALL_PROXY=") || strings.HasPrefix(kv, "all_proxy=")
	})
	for _, kv := range extra {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env = as.SetEnv(env, k, v)
		}
	}
	return env
}

// say puts text in a chat as a notice (Manager.Announce); a chat that is
// gone gets nothing.
func (a *App) say(chat, text string) {
	if chat == "" {
		return
	}
	if an, ok := a.agents.(announcer); ok {
		_ = an.Announce(chat, as.Event{Kind: as.KindNotice, Text: text})
	}
}

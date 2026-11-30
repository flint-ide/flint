package remote

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"flint/internal/remoteproto"
	"flint/internal/settings"
)

// The Hub's remote workspaces (docs/design/remote-workspaces.md): one
// DaemonLink per machine, beside the Conn that carries the terminals, made at
// the user's first Open of a workspace of that machine (after the first-use
// dialog with the exact ssh command) and closed when the machine is changed or
// removed in settings.

// OpenWorkspace connects the machine's remote workspace link, after the
// first-use dialog for its ssh command. A failed attempt leaves the link in
// the failed state, so opening again is the Retry.
func (h *Hub) OpenWorkspace(machineID string) (*DaemonLink, error) {
	h.mu.Lock()
	m, ok := h.machines[machineID]
	closed := h.closed
	h.mu.Unlock()
	switch {
	case closed:
		return nil, ErrClosed
	case !ok:
		return nil, fmt.Errorf("%w %q: add it under Settings ▸ Machines", ErrUnknownMachine, machineID)
	}
	argv, err := DaemonArgv(m)
	if err != nil {
		return nil, err
	}
	if err := h.confirm(m, ConfirmWorkspace, argv); err != nil {
		h.publishWorkspace(WorkspaceStatus{ID: m.ID, State: StateFailed, Kind: KindOther, Error: err.Error()})
		return nil, err
	}
	l, err := h.linkFor(m)
	if err != nil {
		return nil, err
	}
	if err := l.Connect(); err != nil {
		return l, err
	}
	return l, nil
}

// linkFor returns the machine's link, making it when there is none.
func (h *Hub) linkFor(m settings.Machine) (*DaemonLink, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cur, known := h.machines[m.ID]
	switch {
	case h.closed:
		return nil, ErrClosed
	case !known || !sameConnection(cur, m):
		return nil, fmt.Errorf("%w %q: it was changed meanwhile", ErrUnknownMachine, m.ID)
	case h.daemons[m.ID] != nil:
		return h.daemons[m.ID], nil
	}
	l, err := h.cfg.newDaemon(DaemonConfig{
		Machine: m, Version: h.cfg.Version,
		OnStatus: func(st DaemonStatus) { h.onWorkspaceStatus(m, st) },
		OnChanged: func(c remoteproto.Changed) {
			if h.cfg.OnChanged != nil {
				h.cfg.OnChanged(m.ID, c)
			}
		},
		OnLanguage: func(ev LanguageEvent) {
			if h.cfg.OnLanguage != nil {
				h.cfg.OnLanguage(m.ID, ev)
			}
		},
		Confirm: func(ctx context.Context, q remoteproto.ConfirmParams) bool {
			return h.cfg.ConfirmQuestion != nil && h.cfg.ConfirmQuestion(ctx, m, q)
		},
	})
	if err != nil {
		return nil, err
	}
	h.daemons[m.ID] = l
	return l, nil
}

// Workspace returns the machine's link without connecting it.
func (h *Hub) Workspace(machineID string) (*DaemonLink, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.machines[machineID]; !ok {
		return nil, fmt.Errorf("%w %q: add it under Settings ▸ Machines", ErrUnknownMachine, machineID)
	}
	l := h.daemons[machineID]
	if l == nil {
		return nil, fmt.Errorf("%w (%s): no workspace was opened on it in this run", ErrNotConnected, machineID)
	}
	return l, nil
}

// CloseWorkspace ends the machine's link (the daemon keeps running there).
func (h *Hub) CloseWorkspace(machineID string) {
	h.mu.Lock()
	l := h.daemons[machineID]
	delete(h.daemons, machineID)
	delete(h.wsStatus, machineID)
	h.mu.Unlock()
	if l != nil {
		_ = l.Close()
		h.publishWorkspace(WorkspaceStatus{ID: machineID, State: StateIdle})
	}
}

// WorkspaceStatuses lists the machines' workspace link states.
func (h *Hub) WorkspaceStatuses() []WorkspaceStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]WorkspaceStatus, 0, len(h.wsStatus))
	for _, st := range h.wsStatus {
		out = append(out, st)
	}
	slices.SortFunc(out, func(a, b WorkspaceStatus) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (h *Hub) onWorkspaceStatus(m settings.Machine, st DaemonStatus) {
	h.publishWorkspace(WorkspaceStatus{
		ID: m.ID, Name: displayName(m), State: st.State, Kind: st.Kind, Error: st.Err, Stderr: st.Stderr,
		Attempt: st.Attempt, RetryInSeconds: int(st.RetryIn.Seconds()), Version: st.Version,
	})
}

func (h *Hub) publishWorkspace(st WorkspaceStatus) {
	h.mu.Lock()
	if m, ok := h.machines[st.ID]; ok {
		st.Name = displayName(m)
		if st.State == StateClosed {
			delete(h.wsStatus, st.ID)
		} else {
			h.wsStatus[st.ID] = st
		}
	} else {
		delete(h.wsStatus, st.ID)
	}
	h.mu.Unlock()
	if h.cfg.OnWorkspaceStatus != nil {
		h.cfg.OnWorkspaceStatus(st)
	}
}

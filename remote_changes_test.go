package main

import (
	"reflect"
	"testing"

	as "flint/internal/agentsession"
	"flint/internal/features/workflows"
	"flint/internal/remoteproto"
	"flint/internal/remotesession"
)

func TestRemoteTopicMapsAFixedListOfEvents(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []any
		want remoteproto.Changed
		ok   bool
	}{
		{workflows.EventChanged, []any{""}, remoteproto.Changed{Runs: true}, true},
		{eventTasksChanged, nil, remoteproto.Changed{Tasks: true}, true},
		{eventChatQuestions, nil, remoteproto.Changed{Questions: true}, true},
		{eventChatOpened, []any{ChatOpened{}}, remoteproto.Changed{Chats: true}, true},
		{eventAgentEvent, []any{as.Event{SessionID: "c1", Seq: 4, Kind: as.KindTurnEnd}}, remoteproto.Changed{ChatSeqs: map[string]uint64{"c1": 4}}, true},
		{eventAgentEvent, []any{as.Event{SessionID: "c1", Seq: 4}}, remoteproto.Changed{}, false}, // only a number: nothing to fetch
		{eventAgentEvent, []any{as.Event{SessionID: "", Seq: 4}}, remoteproto.Changed{}, false},
		{eventAgentEvent, []any{"not an event"}, remoteproto.Changed{}, false},
		{eventAgentEvent, nil, remoteproto.Changed{}, false},
		{"settings:changed", nil, remoteproto.Changed{}, false},
		{"terminal:output", []any{"id", "secret output"}, remoteproto.Changed{}, false},
	} {
		got, ok := remoteTopic(tc.name, tc.data)
		if ok != tc.ok || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("remoteTopic(%q, %v) = %+v, %v", tc.name, tc.data, got, ok)
		}
	}
}

func TestObserveRemoteWithoutFeedDoesNothing(t *testing.T) {
	a := &App{}
	a.observeRemote(eventTasksChanged, nil) // must not panic
	a.remoteFeed.Store(remotesession.NewFeed(nil))
	a.observeRemote(eventTasksChanged, nil)
}

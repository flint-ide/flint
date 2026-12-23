package agenttask

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestStoreAddFindRemove(t *testing.T) {
	var s Store
	s2, err := s.Add("/r/.git", Task{ID: "a1", Worktree: "/wt/a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 0 {
		t.Error("Add changed the original store")
	}
	s3, _ := s2.Add("/r/.git", Task{ID: "b2", Worktree: "/wt/b"})
	if repo, task, ok := s3.Find("b2"); !ok || repo != "/r/.git" || task.Worktree != "/wt/b" {
		t.Errorf("Find = %q %+v %v", repo, task, ok)
	}
	if id := s3.ByWorktree("/wt/a"); id != "a1" {
		t.Errorf("ByWorktree = %q", id)
	}
	if _, err := s3.Add("/r/.git", Task{ID: "a1"}); err == nil {
		t.Error("duplicate id accepted")
	}
	s4 := s3.Update("a1", func(t Task) Task { t.State = Finished; return t })
	if _, task, _ := s4.Find("a1"); task.State != Finished {
		t.Error("Update lost")
	}
	if _, task, _ := s3.Find("a1"); task.State != "" {
		t.Error("Update changed the original store")
	}
	s5 := s4.Remove("a1").Remove("b2")
	if len(s5) != 0 {
		t.Errorf("empty repository kept: %v", s5)
	}
	if len(s4.List("/r/.git")) != 2 || len(s4.List("/other")) != 0 {
		t.Error("List wrong")
	}
}

func TestStoreBounds(t *testing.T) {
	var s Store
	var err error
	for i := range MaxPerRepo {
		if s, err = s.Add("/r", Task{ID: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Add("/r", Task{ID: "x"}); err == nil {
		t.Error("more than MaxPerRepo tasks accepted")
	}
}

func TestStoreJSONRoundTrip(t *testing.T) {
	s, _ := Store{}.Add("/r/.git", Task{ID: "a1", Title: "Fix", Branch: "agent/fix", Base: "main", Worktree: "/wt", Agent: "claude", CreatedAt: 5})
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var back Store
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if _, task, ok := back.Find("a1"); !ok || task.Branch != "agent/fix" || task.CreatedAt != 5 {
		t.Errorf("round trip = %+v", back)
	}
}

// A task's origin is kept in state.json; a file written before origins
// loads with none, and a task without one writes no key.
func TestStoreOriginRoundTrip(t *testing.T) {
	tests := []struct {
		name, json, want string
	}{
		{"with an origin", `{"/r/.git":[{"id":"a1","prompt":"Fix","origin":"projects:{\"p\":\"/plan\"}"}]}`, `projects:{"p":"/plan"}`},
		{"an old file", `{"/r/.git":[{"id":"a1","prompt":"Fix","joint":"j","lead":true}]}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var s Store
			if err := json.Unmarshal([]byte(tt.json), &s); err != nil {
				t.Fatal(err)
			}
			_, task, ok := s.Find("a1")
			if !ok || task.Origin != tt.want || task.Prompt != "Fix" {
				t.Fatalf("task = %+v", task)
			}
			out, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			var back Store
			if err := json.Unmarshal(out, &back); err != nil {
				t.Fatal(err)
			}
			if _, again, _ := back.Find("a1"); again.Origin != tt.want {
				t.Errorf("after a round trip: %+v", again)
			}
			if tt.want == "" && strings.Contains(string(out), "origin") {
				t.Errorf("a task without an origin writes one: %s", out)
			}
		})
	}
}

func TestValidID(t *testing.T) {
	id := NewID()
	if !ValidID(id) || ValidID("") || ValidID("../x") || ValidID("ABCDEF0123456789") {
		t.Errorf("ValidID wrong for %q", id)
	}
}

// Reviewed marks are kept in state.json, copied (never shared with the old
// store), and a task without any writes no key, as an old file loads.
func TestStoreReviewedMarks(t *testing.T) {
	s, _ := Store{}.Add("/r/.git", Task{ID: "a1"})
	marks := map[string]string{"a.go": "blob:1"}
	s2 := s.SetReviewed("a1", marks)
	marks["b.go"] = "blob:2"
	if _, task, _ := s2.Find("a1"); len(task.Reviewed) != 1 || task.Reviewed["a.go"] != "blob:1" {
		t.Errorf("marks = %v", task.Reviewed)
	}
	if _, task, _ := s.Find("a1"); task.Reviewed != nil {
		t.Error("SetReviewed changed the original store")
	}
	out, err := json.Marshal(s2)
	if err != nil {
		t.Fatal(err)
	}
	var back Store
	if err := json.Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	if _, task, _ := back.Find("a1"); task.Reviewed["a.go"] != "blob:1" {
		t.Errorf("after a round trip: %+v", task)
	}
	cleared := s2.SetReviewed("a1", map[string]string{})
	if out, _ := json.Marshal(cleared); strings.Contains(string(out), "reviewed") {
		t.Errorf("a task without marks writes the key: %s", out)
	}
	var old Store
	if err := json.Unmarshal([]byte(`{"/r/.git":[{"id":"a1","prompt":"Fix"}]}`), &old); err != nil {
		t.Fatal(err)
	}
	if _, task, _ := old.Find("a1"); task.Reviewed != nil {
		t.Errorf("an old file loads marks: %v", task.Reviewed)
	}
}

func TestSetCIRepairOnlyFromTheStateItWasDecidedOn(t *testing.T) {
	s := Store{"/r/.git": {{ID: "a"}, {ID: "b"}}}
	on := &CIRepair{State: RepairWatching, Limit: 3}
	next, ok := s.SetCIRepair("a", nil, on)
	if !ok || s["/r/.git"][0].CIRepair != nil {
		t.Fatal("not set, or the old store changed")
	}
	if _, ok := next.SetCIRepair("a", nil, on); ok {
		t.Error("set over a loop that was not expected")
	}
	if _, ok := next.SetCIRepair("a", &CIRepair{State: RepairWorking, Limit: 3}, nil); ok {
		t.Error("changed from another state")
	}
	same := *on
	if off, ok := next.SetCIRepair("a", &same, nil); !ok {
		t.Error("an equal state was refused")
	} else if _, task, _ := off.Find("a"); task.CIRepair != nil {
		t.Error("still on")
	}
	if _, ok := next.SetCIRepair("gone", nil, on); ok {
		t.Error("set on a task that is gone")
	}
}

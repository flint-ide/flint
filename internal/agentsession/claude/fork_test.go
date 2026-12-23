package claude

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/agentsession"
)

// The lines are cut from what Claude Code 2.1.357 wrote for a turn with a
// tool call: every entry of the transcript carries its uuid.
const positionTurn = `{"type":"assistant","message":{"id":"msg_1","content":[{"type":"tool_use","id":"toolu_1","name":"Read","input":{"file_path":"/FIXTURE_CWD/a.txt"}}]},"parent_tool_use_id":null,"uuid":"bf4c625c-6146-4137-954e-6ed7c142f2ed"}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"hello"}]},"parent_tool_use_id":null,"uuid":"ad53d10b-02a0-4d09-8efd-7b4ded13730a"}
{"type":"assistant","message":{"id":"msg_2","content":[{"type":"text","text":"done"}]},"parent_tool_use_id":null,"uuid":"eb733d5b-cfb5-4651-a33d-4f91754580a9"}
{"type":"assistant","message":{"id":"msg_3","content":[{"type":"text","text":"a sub-agent"}]},"parent_tool_use_id":"toolu_9","uuid":"11111111-cfb5-4651-a33d-4f91754580a9"}
{"type":"result","subtype":"success","is_error":false,"result":"done","uuid":"fe215716-0c5b-4ca5-821e-5446f8b4b7ab"}
`

// A turn's end names the last entry of the main conversation, and Fork
// passes it with the flags of the Agent SDK's forkSession.
func TestForkAtTheEndOfATurn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "turn.jsonl")
	if err := os.WriteFile(path, []byte(positionTurn), 0o600); err != nil {
		t.Fatal(err)
	}
	h := startFake(t, "raw:"+path)
	if _, err := h.d.Prompt(context.Background(), h.info.ID, "go", nil); err != nil {
		t.Fatal(err)
	}
	ends := ofKind(h.rec.all(), agentsession.KindTurnEnd)
	const last = "eb733d5b-cfb5-4651-a33d-4f91754580a9"
	if len(ends) != 1 || ends[0].Position != last {
		t.Fatalf("turn ends = %+v, want position %s", ends, last)
	}

	info, err := h.d.Fork(context.Background(), h.cwd, h.info.ID, last, h.rec.sink)
	if err != nil {
		t.Fatal(err)
	}
	if info.ID == h.info.ID {
		t.Error("the copy has the id of the original")
	}
	log, err := os.ReadFile(h.log)
	if err != nil {
		t.Fatal(err)
	}
	want := `"--resume","` + h.info.ID + `","--fork-session","--session-id","` + info.ID + `","--resume-session-at","` + last + `"`
	if !strings.Contains(string(log), want) {
		t.Errorf("no %s in\n%s", want, log)
	}
}

func TestForkRefusesWhatIsNoID(t *testing.T) {
	d := New(Options{Binary: "/does/not/exist"})
	const id = "11111111-1111-4111-8111-111111111111"
	for _, c := range [][2]string{{id, ""}, {id, "--print"}, {"", id}, {"../x", id}} {
		if _, err := d.Fork(context.Background(), t.TempDir(), c[0], c[1], func(agentsession.Event) {}); err == nil || !strings.Contains(err.Error(), "invalid point") {
			t.Errorf("Fork(%q, %q) = %v", c[0], c[1], err)
		}
	}
}

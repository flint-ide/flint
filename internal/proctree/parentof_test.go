package proctree

import "testing"

func TestParentOf(t *testing.T) {
	tests := []struct {
		name          string
		child, parent uint64
		ppid, want    int
	}{
		{"older parent", 200, 100, 7, 7},
		{"same start", 100, 100, 7, 7},
		{"recycled: the parent is younger than its child", 100, 200, 7, 0},
		{"parent unknown (gone or protected)", 100, 0, 7, 7},
		{"child unknown", 0, 200, 7, 7},
		{"no parent", 100, 0, 0, 0},
	}
	for _, tt := range tests {
		if got := parentOf(tt.child, tt.parent, tt.ppid); got != tt.want {
			t.Errorf("%s: parentOf = %d, want %d", tt.name, got, tt.want)
		}
	}
}

package hostmode

import "testing"

func TestCheckDescriptor(t *testing.T) {
	const me, other = "S-1-5-21-1-2-3-1001", "S-1-5-21-1-2-3-1002"
	own := []aceInfo{{me, true}, {sidSystem, true}}
	tests := []struct {
		name      string
		owner     string
		protected bool
		aces      []aceInfo
		need      bool
		bad       bool
	}{
		{"private directory", me, true, own, true, false},
		{"private file inheriting", me, false, own, false, false},
		{"elevated owner", sidAdministrators, true, own, true, false},
		{"only the user", me, true, []aceInfo{{me, true}}, true, false},
		{"owned by another user", other, true, own, true, true},
		{"Everyone may read", me, true, append(append([]aceInfo{}, own...), aceInfo{"S-1-1-0", true}), true, true},
		{"Administrators listed", me, true, append(append([]aceInfo{}, own...), aceInfo{sidAdministrators, true}), true, true},
		{"another user listed", me, true, append(append([]aceInfo{}, own...), aceInfo{other, true}), false, true},
		{"a deny entry is unexpected", me, true, append(append([]aceInfo{}, own...), aceInfo{other, false}), true, true},
		{"directory not protected", me, false, own, true, true},
		{"no entries", me, true, nil, true, true},
	}
	for _, tt := range tests {
		err := checkDescriptor(tt.owner, tt.protected, tt.aces, me, tt.need)
		if (err != nil) != tt.bad {
			t.Errorf("%s: checkDescriptor = %v, bad=%v", tt.name, err, tt.bad)
		}
	}
}

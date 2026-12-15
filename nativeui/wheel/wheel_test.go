package wheel

import "testing"

func TestStep(t *testing.T) {
	for _, c := range []struct {
		d    float32
		x11  bool
		want float32
	}{
		{10, true, 60},    // an X11 notch: 3 lines of 20
		{-10, true, -60},  // up
		{3.5, true, 3.5},  // a touchpad step on Wayland
		{100, true, 100},  // a Wayland notch
		{10, false, 10},   // macOS or Windows: as it is
		{2, false, 2},     // a macOS touchpad step
		{120, false, 120}, // a Windows notch
	} {
		if got := step(c.d, 20, 3, c.x11); got != c.want {
			t.Errorf("step(%v, x11=%v) = %v, want %v", c.d, c.x11, got, c.want)
		}
	}
}

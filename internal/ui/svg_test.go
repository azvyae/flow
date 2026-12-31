package ui

import "testing"

// Every icon must parse to the end and stay on its 256 grid.
func TestIconsParse(t *testing.T) {
	for name, d := range iconPaths {
		segs := parsePath(d)
		if len(segs) < 3 || segs[0].op != 'M' {
			t.Errorf("%s: %d segments", name, len(segs))
			continue
		}
		if last := d[len(d)-1]; (last == 'Z' || last == 'z') && segs[len(segs)-1].op != 'Z' {
			t.Errorf("%s: stopped early", name)
		}
		for _, s := range segs {
			p := s.a
			if s.op == 'C' {
				p = s.c
			}
			if p.X < -0.5 || p.Y < -0.5 || p.X > 256.5 || p.Y > 256.5 {
				t.Errorf("%s: point %v off the grid", name, p)
				break
			}
		}
	}
}

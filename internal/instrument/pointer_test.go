package instrument

import "testing"

// Movements add up both ways until they are taken, and are taken once.
func TestTurnsAddUp(t *testing.T) {
	r := &runner{}
	r.turns.ready = make(chan struct{}, 1)
	r.addTurn(0.25, -0.5)
	r.addTurn(0.5, 0.25)
	r.addLetGo()
	if dx, dy, _, touched, letGo := r.takeTurn(); dx != 0.75 || dy != -0.25 || touched || !letGo {
		t.Errorf("took %v, %v, touched %v, let go %v", dx, dy, touched, letGo)
	}
	if dx, dy, _, touched, letGo := r.takeTurn(); dx != 0 || dy != 0 || touched || letGo {
		t.Errorf("took again %v, %v, touched %v, let go %v", dx, dy, touched, letGo)
	}
}

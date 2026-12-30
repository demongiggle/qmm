package server

import (
	"os"
	"testing"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestPaneControlTargetsAndFreeze(t *testing.T) {
	s, _ := newHelpServer(80, 24)
	w := s.activeWindow()
	w.tree.Swap(1, 2)
	w.zoomed = true
	req := protocol.PaneRequest{Name: s.sessionName(), PID: os.Getpid(), Window: 0, Pane: 0}
	if _, p, err := s.resolvePane(req); err != nil || p.id != 2 {
		t.Fatalf("screen target after swap: %v, %v", p, err)
	}
	w.frozen = true
	run := func(action string) protocol.PaneResult {
		req.Action = action
		call := paneCall{req, make(chan protocol.PaneResult, 1)}
		s.handlePaneCall(call)
		return <-call.reply
	}
	for _, action := range []string{"split", "send-keys"} {
		if result := run(action); result.Error != "window is frozen" {
			t.Errorf("%s: %+v", action, result)
		}
	}
	if result := run("capture-pane"); result.Error != "" || result.Output == "" {
		t.Errorf("capture: %+v", result)
	}
	req.PID++
	if result := run("capture-pane"); result.Error == "" {
		t.Fatal("accepted stale session identity")
	}
}

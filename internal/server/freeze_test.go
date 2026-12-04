package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestFrozenWindowBlocksInputAndLayoutAcrossClients(t *testing.T) {
	s, c := newMovePaneTestServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	w := s.activeWindow()
	id := w.activePane
	path := filepath.Join(t.TempDir(), "pane-input")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s.sess.panes[id].ptmx = f
	w.zoomed = true
	peer.displayPanesOpen = true
	input := func(c *clientConn, data string) {
		s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte(data)}})
	}
	input(c, "\x01f")
	if !w.frozen || peer.displayPanesOpen || !strings.Contains(frameText(*peer.frame), "Ctrl-A f to thaw") {
		t.Fatal("freeze did not reach peer")
	}
	input(peer, "ignored\x01o\x01z\x01|\x01x\x01\x01")
	for _, action := range []any{protocol.ActionCyclePane{}, protocol.ActionToggleZoom{}, protocol.ActionKillPane{}, protocol.ActionSplit{}, protocol.ActionWheel{Delta: -1}} {
		s.handleClientMessage(clientMsg{peer, action})
	}
	if w.activePane != id || !w.zoomed || w.tree.Len() != 2 || peer.copyMode != nil {
		t.Fatal("frozen window accepted an operation")
	}
	input(peer, "\x01n")
	if s.sess.activeWindow().displayNumber() != 1 {
		t.Fatal("navigation blocked")
	}
	found := false
	for _, tab := range peer.frame.Tabs {
		if tab.Index == 0 && tab.Frozen {
			found = true
		}
	}
	if !found {
		t.Fatal("inactive frozen tab missing")
	}
	if s.sess.movePaneToWindow(3, 0, s.contentRect()) || s.sess.setWindowOrder([]*window{s.activeWindow(), w, s.sess.windowAt(2)}) {
		t.Fatal("inactive frozen window mutated")
	}
	input(peer, "\x01&")
	if peer.confirmOpen || s.shutdownRequested {
		t.Fatal("shutdown accepted while a window was frozen")
	}
	input(peer, "\x01l")
	input(peer, "\x01fresumed")
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "resumed" || w.frozen {
		t.Fatalf("thawed input = %q, err %v", data, err)
	}
}

func TestFreezeHintFitsNarrowWindow(t *testing.T) {
	s, c := newMovePaneTestServer(minCols, minRows)
	s.activeWindow().name = strings.Repeat("w", 100)
	fireBinding(s, c, "f")
	if got := frameText(*c.frame); !strings.Contains(got, "[F]") || !strings.Contains(got, "Frozen · Ctrl-A f to thaw") {
		t.Fatalf("frozen status at minimum width:\n%s", got)
	}
}

func TestFreezeCancelsPeerSwapBeforeRelease(t *testing.T) {
	s, c := newMovePaneTestServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	w := s.activeWindow()
	before := w.tree.Compute(s.contentRect())[1]
	preview := protocol.ActionMovePanePreview{PaneID: 1, TargetWindow: protocol.MoveTargetPane, TargetPane: 2}
	s.handleClientMessage(clientMsg{peer, preview})
	if peer.paneMove == nil || !peer.paneMove.hasTarget {
		t.Fatal("missing swap preview")
	}
	fireBinding(s, c, "f")
	s.handleClientMessage(clientMsg{peer, protocol.ActionMovePaneCommit(preview)})
	if peer.paneMove != nil || w.tree.Compute(s.contentRect())[1] != before {
		t.Fatal("peer release changed frozen window")
	}
}

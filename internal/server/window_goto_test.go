package server

import (
	"strconv"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/vt10x"
)

// addTestWindow gives the session another window so numeric jumps have
// somewhere to go. Window indices are sparse, like after closing windows.
func addTestWindow(t *testing.T, s *Server, index int) {
	t.Helper()
	id := 100 + index
	s.sess.windows.insert(index, &window{
		tree:       layout.New(id),
		activePane: id,
		name:       "w" + strconv.Itoa(index),
	})
	s.sess.panes[id] = &pane{id: id, vt: vt10x.New(vt10x.WithSize(39, 23))}
}

func TestWindowCycleSkipsClosedNumbersAndWraps(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 2)
	addTestWindow(t, s, 7)
	for _, step := range []struct {
		key  string
		want int
	}{
		{"n", 2},
		{"n", 7},
		{"n", 0},
		{"p", 7},
		{"p", 2},
		{"l", 7},
	} {
		sendBehaviorInput(s, c, "\x01"+step.key)
		tabs := behaviorFrame(t, c).Tabs
		if len(tabs) != 3 || tabs[0].Index != 0 || tabs[1].Index != 2 || tabs[2].Index != 7 {
			t.Fatalf("tabs after prefix %s = %+v, want ordered indices 0, 2, 7", step.key, tabs)
		}
		for _, tab := range tabs {
			if tab.Active != (tab.Index == step.want) {
				t.Errorf("prefix %s: tab %d active = %t, want only tab %d active", step.key, tab.Index, tab.Active, step.want)
			}
		}
	}
}

func TestActiveWindowExitSelectsPreviousOrFirst(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 2)
	addTestWindow(t, s, 7)
	sendBehaviorInput(s, c, "\x017")
	active := behaviorActivePane(t, c)
	if active.ID != 107 {
		t.Fatalf("selected pane = %d, want pane 107 in window 7", active.ID)
	}
	if s.handlePaneExit(active.ID) {
		t.Fatal("closing window 7 ended a session with other windows")
	}
	tabs := behaviorFrame(t, c).Tabs
	if len(tabs) != 2 || tabs[0].Index != 0 || tabs[0].Active || tabs[1].Index != 2 || !tabs[1].Active {
		t.Fatalf("tabs after exit of window 7 = %+v, want previous window 2 active", tabs)
	}

	// Closing the first window moves focus to the new first window.
	sendBehaviorInput(s, c, "\x010")
	for _, id := range s.sess.windowAt(0).tree.Panes() {
		if s.handlePaneExit(id) {
			t.Fatal("closing window 0 ended a session with another window")
		}
	}
	tabs = behaviorFrame(t, c).Tabs
	if len(tabs) != 1 || tabs[0].Index != 2 || !tabs[0].Active {
		t.Fatalf("tabs after exit of first window = %+v, want window 2 active", tabs)
	}
}

func TestLastWindowDoesNotFollowReusedNumber(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 1)
	addTestWindow(t, s, 2)
	sendBehaviorInput(s, c, "\x011", "\x012")
	if s.handlePaneExit(101) {
		t.Fatal("closing the previous window ended the session")
	}
	addTestWindow(t, s, 1)
	before := s.activeWindow()
	sendBehaviorInput(s, c, "\x01l")
	if s.activeWindow() != before {
		t.Fatal("last-window binding selected a new window that reused the closed window's number")
	}
}

func TestWindowGotoSingleDigitSelectsImmediately(t *testing.T) {
	for d := '0'; d <= '9'; d++ {
		if !isExactBinding(string(d)) {
			t.Fatalf("prefix %c is not bound", d)
		}
	}
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 1)

	s.handleInput(c, []byte("\x011"))
	if c.windowGotoOpen {
		t.Fatalf("single-digit jump stayed open: input=%q", c.windowGotoInput)
	}
	if s.sess.activeWindow().displayNumber() != 1 {
		t.Fatalf("active window = %d, want 1", s.sess.activeWindow().displayNumber())
	}
}

func TestWindowGotoAmbiguousDigitWaitsForSecond(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 1)
	addTestWindow(t, s, 10)

	// "1" could be window 1 or the start of window 10, so it waits.
	s.handleInput(c, []byte("\x011"))
	if !c.windowGotoOpen || c.windowGotoInput != "1" {
		t.Fatalf("ambiguous first digit = open:%v input:%q, want true/\"1\"", c.windowGotoOpen, c.windowGotoInput)
	}
	if s.sess.activeWindow().displayNumber() != 0 {
		t.Fatalf("active window changed early: %d", s.sess.activeWindow().displayNumber())
	}

	s.handleInput(c, []byte("0"))
	if c.windowGotoOpen {
		t.Fatalf("two-digit jump stayed open: input=%q", c.windowGotoInput)
	}
	if s.sess.activeWindow().displayNumber() != 10 {
		t.Fatalf("active window = %d, want 10", s.sess.activeWindow().displayNumber())
	}
	if s.sess.windows.last.displayNumber() != 0 {
		t.Fatalf("last window = %d, want 0", s.sess.windows.last.displayNumber())
	}
}

func TestWindowGotoDigitsInOneInputMessage(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 1)
	addTestWindow(t, s, 10)

	// The second digit can arrive in the same client message as prefix+first.
	s.handleInput(c, []byte("\x0110"))
	if c.windowGotoOpen || s.sess.activeWindow().displayNumber() != 10 {
		t.Fatalf("same-message jump = open:%v active:%d, want false/10", c.windowGotoOpen, s.sess.activeWindow().displayNumber())
	}
}

func TestWindowGotoTimeoutCommitsFirstDigit(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 1)
	addTestWindow(t, s, 10)

	s.handleInput(c, []byte("\x011"))
	c.windowGotoDeadline = time.Now().Add(-time.Millisecond)
	s.expireWindowGoto()
	if c.windowGotoOpen {
		t.Fatalf("timed-out jump stayed open: input=%q", c.windowGotoInput)
	}
	if s.sess.activeWindow().displayNumber() != 1 {
		t.Fatalf("active window after timeout = %d, want 1", s.sess.activeWindow().displayNumber())
	}
}

func TestWindowGotoEnterCommitsAmbiguousInput(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 1)
	addTestWindow(t, s, 10)

	s.handleInput(c, []byte("\x011"))
	s.handleInput(c, []byte("\r"))
	if c.windowGotoOpen || s.sess.activeWindow().displayNumber() != 1 {
		t.Fatalf("Enter jump = open:%v active:%d, want false/1", c.windowGotoOpen, s.sess.activeWindow().displayNumber())
	}
}

func TestWindowGotoCancelsAndRejectsInvalidNumbers(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 1)
	addTestWindow(t, s, 10)

	// Backspacing the only digit cancels the jump.
	s.handleInput(c, []byte("\x011\x7f"))
	if c.windowGotoOpen || s.sess.activeWindow().displayNumber() != 0 {
		t.Fatalf("backspace cancel = open:%v active:%d, want false/0", c.windowGotoOpen, s.sess.activeWindow().displayNumber())
	}
	// Esc also cancels.
	s.handleInput(c, []byte("\x011\x1b"))
	if c.windowGotoOpen || s.sess.activeWindow().displayNumber() != 0 {
		t.Fatalf("Esc cancel = open:%v active:%d, want false/0", c.windowGotoOpen, s.sess.activeWindow().displayNumber())
	}
	// A digit with no matching window rings the bell and stays put.
	s.handleInput(c, []byte("\x019"))
	if c.windowGotoOpen || s.sess.activeWindow().displayNumber() != 0 {
		t.Fatalf("invalid jump = open:%v active:%d, want false/0", c.windowGotoOpen, s.sess.activeWindow().displayNumber())
	}
	foundNotice := false
	for _, msg := range c.queue {
		if _, ok := msg.(protocol.Notice); ok {
			foundNotice = true
		}
	}
	if !foundNotice {
		t.Fatal("invalid window number did not enqueue a notice")
	}
}

func TestWindowGotoNonDigitCommitsThenPassesThrough(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 1)
	addTestWindow(t, s, 10)

	s.handleInput(c, []byte("\x011"))
	// A new prefix is not part of the number: commit window 1, then let the
	// prefix start a fresh chord that cycles to the next window.
	s.handleInput(c, []byte("\x01n"))
	if c.windowGotoOpen {
		t.Fatalf("pending jump survived a non-digit: input=%q", c.windowGotoInput)
	}
	if s.sess.activeWindow().displayNumber() != 10 {
		t.Fatalf("active window = %d, want 10 after commit plus cycle", s.sess.activeWindow().displayNumber())
	}
}

func TestWindowGotoEscapeSequenceCommitsInsteadOfCancelling(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 1)
	addTestWindow(t, s, 10)

	s.handleInput(c, []byte("\x011"))
	// Arrow keys start with ESC. Only a lone ESC cancels; a full sequence is
	// outside the number, so the prefix commits and the sequence passes on.
	if consumed := s.consumeWindowGotoInput(c, []byte("\x1b[A")); consumed {
		t.Fatal("escape sequence was consumed as a cancel")
	}
	if c.windowGotoOpen || s.sess.activeWindow().displayNumber() != 1 {
		t.Fatalf("escape-sequence commit = open:%v active:%d, want false/1", c.windowGotoOpen, s.sess.activeWindow().displayNumber())
	}
}

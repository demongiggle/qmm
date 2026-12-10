package server

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
)

// Feed the same byte stream as a pane PTY without a shell or socket
// connection. Synchronize on the real pane read loop's render notification.
func newPaneOutputFixture(t *testing.T) (*Server, *clientConn, func(string)) {
	t.Helper()
	s, c := newHelpServer(48, 10)
	s.sess.windowAt(0).tree = layout.New(1)
	delete(s.sess.panes, 2)
	s.relayout()
	p := s.sess.activePane()
	p.initTerminal(48, 9)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	p.ptmx = r
	ready := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.readLoop(func() {
			select {
			case ready <- struct{}{}:
			default:
			}
		})
	}()
	t.Cleanup(func() {
		_ = w.Close()
		_ = r.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("pane output reader did not stop")
		}
	})
	return s, c, func(output string) {
		t.Helper()
		if _, err := w.WriteString(output); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ready:
			s.broadcast()
		case <-time.After(3 * time.Second):
			t.Fatal("pane output did not reach the compositor")
		}
	}
}

func requireFrameRow(t *testing.T, frame protocol.Frame, y int, want string) {
	t.Helper()
	var row strings.Builder
	for x := 0; x < frame.Cols; x++ {
		row.WriteRune(cellAt(frame, x, y).Ch)
	}
	if got := strings.TrimRight(row.String(), " "); got != want {
		t.Errorf("frame row %d = %q, want %q", y, got, want)
	}
}

func TestPaneOutputCompletesSplitCSIBeforeRenderingAndRecording(t *testing.T) {
	s, c, output := newPaneOutputFixture(t)
	// Each call waits for the input chunk to be parsed and for a frame.
	output("\x1b[1;38;5;")
	requireFrameRow(t, behaviorFrame(t, c), 0, "")
	output("196m歷史\x1b[0m")
	frame := behaviorFrame(t, c)
	requireFrameRow(t, frame, 0, "歷 史")
	if cell := cellAt(frame, 0, 0); cell.FG != 196 || cell.Style&protocol.StyleBold == 0 {
		t.Fatalf("live cell = %+v, want bold text with palette index 196", cell)
	}
	output(strings.Repeat("\r\nnext", 9))
	sendBehaviorInput(s, c, "\x01[", "g", "g")
	frame = behaviorFrame(t, c)
	requireFrameRow(t, frame, 0, "歷 史")
	if cell := cellAt(frame, 2, 0); cell.FG != 196 || cell.Style&protocol.StyleBold == 0 {
		t.Errorf("history cell = %+v, want the original bold text and color", cell)
	}
	sendBehaviorInput(s, c, "y")
	if clip, ok := queuedClipboard(c); !ok || clip.Text != "歷史" {
		t.Fatalf("clipboard from styled history = %#v, want 歷史", clip)
	}
}

func TestPaneOutputShrinkAndGrowKeepsVisibleTailAndExistingHistory(t *testing.T) {
	s, c, output := newPaneOutputFixture(t)
	s.handleClientMessage(clientMsg{c, protocol.Resize{Cols: 52, Rows: 14}})
	var lines []string
	for i := 1; i <= 13; i++ {
		lines = append(lines, fmt.Sprintf("main-%02d", i))
	}
	lastRow := strings.Repeat("x", 40)
	lines = append(lines, lastRow+"cropped")
	output(strings.Join(lines, "\r\n"))
	orig := behaviorFrame(t, c)
	requireFrameRow(t, orig, 0, "main-02")
	requireFrameRow(t, orig, 12, lastRow+"cropped")

	// Shrinking wraps the 47-char tail onto two rows and pushes overflow rows
	// into scrollback instead of discarding them.
	s.handleClientMessage(clientMsg{c, protocol.Resize{Cols: 40, Rows: 10}})
	small := behaviorFrame(t, c)
	requireFrameRow(t, small, 0, "main-07")
	requireFrameRow(t, small, 7, lastRow)
	requireFrameRow(t, small, 8, "cropped")
	if small.CursorX != 7 || small.CursorY != 8 || !small.CursorVisible {
		t.Fatalf("cursor after shrink = (%d,%d), visible=%t", small.CursorX, small.CursorY, small.CursorVisible)
	}

	// Growing back unwraps the tail and pulls overflowed rows back from scrollback.
	s.handleClientMessage(clientMsg{c, protocol.Resize{Cols: 52, Rows: 14}})
	grown := behaviorFrame(t, c)
	requireFrameRow(t, grown, 0, "main-02")
	requireFrameRow(t, grown, 12, lastRow+"cropped")
	if grown.CursorX != orig.CursorX || grown.CursorY != orig.CursorY {
		t.Fatalf("cursor after grow = (%d,%d), want (%d,%d)", grown.CursorX, grown.CursorY, orig.CursorX, orig.CursorY)
	}

	sendBehaviorInput(s, c, "\x01[", "g", "g")
	frame := behaviorFrame(t, c)
	requireFrameRow(t, frame, 0, "main-01")
	requireFrameRow(t, frame, 1, "main-02")
	if !strings.Contains(frameText(frame), "line 1/14") {
		t.Fatalf("copy buffer should retain all 14 lines:\n%s", frameText(frame))
	}
}

func TestPaneOutputResizesWhileAlternateScreenIsActive(t *testing.T) {
	for _, mode := range []struct {
		decMode     string
		savesCursor bool
	}{
		{"1049", true},
		{"1047", false},
		{"47", false},
	} {
		t.Run(mode.decMode, func(t *testing.T) {
			s, c, output := newPaneOutputFixture(t)
			s.handleClientMessage(clientMsg{c, protocol.Resize{Cols: 52, Rows: 14}})
			var lines []string
			for i := 1; i <= 14; i++ {
				lines = append(lines, fmt.Sprintf("main-%02d", i))
			}
			output(strings.Join(lines, "\r\n") + "\x1b[3;7H")
			main := behaviorFrame(t, c)
			output("\x1b[?" + mode.decMode + "h\x1b[Halt-first\r\nalt-second")

			s.handleClientMessage(clientMsg{c, protocol.Resize{Cols: 40, Rows: 10}})
			alt := behaviorFrame(t, c)
			requireFrameRow(t, alt, 0, "alt-first")
			requireFrameRow(t, alt, 1, "alt-second")
			output("\x1b[9;1H" + strings.Repeat("alt-scroll\r\n", 3) + "alt-tail")
			s.handleClientMessage(clientMsg{c, protocol.Resize{Cols: 50, Rows: 13}})
			alt = behaviorFrame(t, c)
			requireFrameRow(t, alt, 8, "alt-tail")
			requireFrameRow(t, alt, 9, "")

			output("\x1b[?" + mode.decMode + "l")
			restored := behaviorFrame(t, c)
			requireFrameRow(t, restored, 0, "main-03")
			requireFrameRow(t, restored, 8, "main-11")
			requireFrameRow(t, restored, 11, "main-14")
			wantX, wantY := alt.CursorX, alt.CursorY
			if mode.savesCursor {
				// main-04 moved up one row when the 13-row main screen resized to 12 rows.
				wantX, wantY = main.CursorX, main.CursorY-1
			}
			if restored.CursorX != wantX || restored.CursorY != wantY {
				t.Errorf("cursor after leaving mode %s = (%d,%d), want (%d,%d)", mode.decMode, restored.CursorX, restored.CursorY, wantX, wantY)
			}

			sendBehaviorInput(s, c, "\x01[", "g", "g")
			buffer := behaviorFrame(t, c)
			requireFrameRow(t, buffer, 0, "main-01")
			requireFrameRow(t, buffer, 1, "main-02")
			if text := frameText(buffer); !strings.Contains(text, "line 1/14") || strings.Contains(text, "alt-") {
				t.Fatalf("alternate screen affected normal scrollback:\n%s", text)
			}
		})
	}
}

func TestPaneOutputPreservesMainHistoryThroughAlternateScreenAndResize(t *testing.T) {
	s, c, output := newPaneOutputFixture(t)
	output("\x1b[1;31m歷史A\x1b[0m\r\n" + strings.Join([]string{
		"main-two", "main-three", "main-four", "main-five", "main-six",
		"main-seven", "main-eight", "main-nine", "main-ten",
	}, "\r\n"))
	main := behaviorFrame(t, c)
	requireFrameRow(t, main, 0, "main-two")
	requireFrameRow(t, main, 8, "main-ten")

	output("\x1b[?1049h\x1b[H" + strings.Repeat("alternate-output\r\n", 10) + "alternate-last")
	alt := behaviorFrame(t, c)
	requireFrameRow(t, alt, 8, "alternate-last")
	if strings.Contains(frameText(alt), "main-two") {
		t.Fatal("main screen is still visible on the alternate screen")
	}
	output("\x1b[?1049l")
	restored := behaviorFrame(t, c)
	requireFrameRow(t, restored, 0, "main-two")
	requireFrameRow(t, restored, 8, "main-ten")
	if restored.CursorX != main.CursorX || restored.CursorY != main.CursorY {
		t.Error("main-screen cursor moved after leaving the alternate screen")
	}

	s.handleClientMessage(clientMsg{c, protocol.Resize{Cols: 48, Rows: 12}})
	sendBehaviorInput(s, c, "\x01[", "g", "g")
	copyFrame := behaviorFrame(t, c)
	requireFrameRow(t, copyFrame, 0, "歷 史 A")
	requireFrameRow(t, copyFrame, 1, "main-two")
	if cell := cellAt(copyFrame, 2, 0); cell.FG != 9 || cell.Style&protocol.StyleBold == 0 {
		t.Errorf("historical cell = %+v, want bold red text", cell)
	}
	if strings.Contains(frameText(copyFrame), "alternate-output") {
		t.Fatal("alternate-screen redraws leaked into copy history")
	}
	sendBehaviorInput(s, c, "y")
	if clip, ok := queuedClipboard(c); !ok || clip.Text != "歷史A" {
		t.Fatalf("copied history row = %#v, want 歷史A", clip)
	}
}

func TestPaneOutputScrollRegionAndWideSearchMatchVisibleColumns(t *testing.T) {
	s, c, output := newPaneOutputFixture(t)
	output("HEADER\r\nregion-out\r\nregion-kept\r\n字字hit\r\nFOOTER")
	output("\x1b[2;4r\x1b[4;1H\r\nregion-new")
	frame := behaviorFrame(t, c)
	for row, want := range []string{"HEADER", "region-kept", "字 字 hit", "region-new", "FOOTER"} {
		requireFrameRow(t, frame, row, want)
	}

	sendBehaviorInput(s, c, "\x01[", "g", "g")
	buffer := behaviorFrame(t, c)
	if text := frameText(buffer); strings.Contains(text, "region-out") || !strings.Contains(text, "line 1/9") {
		t.Fatalf("scrolling a region below the top polluted history:\n%s", text)
	}
	sendBehaviorInput(s, c, "/", "hit", "\r")
	text := frameText(behaviorFrame(t, c))
	if !strings.Contains(text, "line 3/9  col 5") {
		t.Fatalf("search did not land after two double-width characters:\n%s", text)
	}
	sendBehaviorInput(s, c, "v", "2", "l", "y")
	if clip, ok := queuedClipboard(c); !ok || clip.Text != "hit" {
		t.Fatalf("copied search match = %#v, want hit", clip)
	}
}

func TestCopyPasteBufferIsSharedButClipboardIsClientLocal(t *testing.T) {
	s, owner := newHelpServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	input := capturePaneInput(t, s.sess.activePane())
	sendBehaviorInput(s, peer, "\x01]")
	if len(peer.queue) != 1 || peer.queue[0] != (protocol.Notice{Text: "qmm: paste buffer is empty"}) {
		t.Fatalf("empty paste response = %#v", peer.queue)
	}
	requirePaneInput(t, input, "")

	writePaneText(t, s, 1, "共享 clipboard")
	sendBehaviorInput(s, owner, "\x01[", "y")
	if clip, ok := queuedClipboard(owner); !ok || clip.Text != "共享 clipboard" {
		t.Fatalf("owner clipboard = %#v", clip)
	}
	if clip, ok := queuedClipboard(peer); ok {
		t.Fatalf("copy also sent a clipboard message to the peer: %#v", clip)
	}
	sendBehaviorInput(s, peer, "\x01]")
	requirePaneInput(t, input, "共享 clipboard")

	// Copying a blank line emits nothing and keeps the previous paste payload.
	sendBehaviorInput(s, owner, "\x01o", "\x01[", "y", "\x01o")
	if len(owner.queue) != 1 {
		t.Fatalf("copying a blank line sent a message: %#v", owner.queue)
	}
	sendBehaviorInput(s, peer, "\x01]")
	requirePaneInput(t, input, "共享 clipboard共享 clipboard")
}

func TestPaneHistoryFirstScrollAfterShrink(t *testing.T) {
	s, c, output := newPaneOutputFixture(t)
	s.handleClientMessage(clientMsg{c, protocol.Resize{Cols: 52, Rows: 14}})
	var lines []string
	for i := 1; i <= 14; i++ {
		lines = append(lines, fmt.Sprintf("main-%02d", i))
	}
	output(strings.Join(lines, "\r\n"))
	s.handleClientMessage(clientMsg{c, protocol.Resize{Cols: 40, Rows: 10}})
	requireFrameRow(t, behaviorFrame(t, c), 0, "main-06")
	output("\r\nmain-15")
	requireFrameRow(t, behaviorFrame(t, c), 0, "main-07")
	sendBehaviorInput(s, c, "\x01[", "g", "g")
	requireFrameRow(t, behaviorFrame(t, c), 0, "main-01")
	requireFrameRow(t, behaviorFrame(t, c), 1, "main-02")
	requireFrameRow(t, behaviorFrame(t, c), 5, "main-06")
}

func TestPaneHistoryBoldColorAcrossReads(t *testing.T) {
	const red = "\x1b[1;31mRED\x1b[0m"
	scroll := strings.Repeat("\r\nnext", 9)
	for name, chunks := range map[string][]string{"one read": {red + scroll}, "two reads": {red, scroll}} {
		t.Run(name, func(t *testing.T) {
			s, c, output := newPaneOutputFixture(t)
			for _, chunk := range chunks {
				output(chunk)
			}
			sendBehaviorInput(s, c, "\x01[", "g", "g")
			frame := behaviorFrame(t, c)
			requireFrameRow(t, frame, 0, "RED")
			if cell := cellAt(frame, 1, 0); cell.FG != 9 || cell.Style&protocol.StyleBold == 0 {
				t.Errorf("history cell = %+v, want VT bold bright red", cell)
			}
		})
	}
}

func TestPaneOutputChineseInputCursorAndNoSpuriousSpaces(t *testing.T) {
	_, c, output := newPaneOutputFixture(t)

	// Simulate a shell prompt + typing Chinese with column positioning (CHA),
	// cursor stepping left/right by 2 columns, and inserting in place via ICH.
	output("$ 你\x1b[5G好\x1b[7G世\x1b[9G界")
	frame := behaviorFrame(t, c)
	// Each double-width glyph occupies its cell plus one continuation cell;
	// there must be no extra space cell between adjacent Chinese characters.
	requireFrameRow(t, frame, 0, "$ 你 好 世 界")
	if frame.CursorX != 10 || frame.CursorY != 0 {
		t.Fatalf("cursor after typing Chinese = (%d,%d), want (10,0)", frame.CursorX, frame.CursorY)
	}

	// Pressing Left once in readline emits \b\b (2 columns): cursor lands on '界' (col 8), not '世' (col 6).
	output("\b\b")
	frame = behaviorFrame(t, c)
	if frame.CursorX != 8 || frame.CursorY != 0 {
		t.Fatalf("cursor after one Left = (%d,%d), want (8,0) on '界'", frame.CursorX, frame.CursorY)
	}

	// Pressing Left again emits CSI 2 D: cursor lands on '世' (col 6).
	output("\x1b[2D")
	frame = behaviorFrame(t, c)
	if frame.CursorX != 6 || frame.CursorY != 0 {
		t.Fatalf("cursor after second Left = (%d,%d), want (6,0) on '世'", frame.CursorX, frame.CursorY)
	}

	// Inserting '的' before '世' via ICH (CSI 2 @) inserts no stray space.
	output("\x1b[2@的")
	frame = behaviorFrame(t, c)
	requireFrameRow(t, frame, 0, "$ 你 好 的 世 界")
	if frame.CursorX != 8 || frame.CursorY != 0 {
		t.Fatalf("cursor after inserting '的' = (%d,%d), want (8,0) on '世'", frame.CursorX, frame.CursorY)
	}

	// Stepping Right once via CSI 2 C lands on '界' (col 10).
	output("\x1b[2C")
	frame = behaviorFrame(t, c)
	if frame.CursorX != 10 || frame.CursorY != 0 {
		t.Fatalf("cursor after Right = (%d,%d), want (10,0) on '界'", frame.CursorX, frame.CursorY)
	}
}

func TestSplitPaneShrinkAndEnlargePreservesLeftPaneContent(t *testing.T) {
	s, c := newHelpServer(80, 12)
	w := s.activeWindow()
	w.tree = layout.New(1)
	if !w.tree.Split(1, 2, layout.Vertical) {
		t.Fatal("split failed")
	}
	w.activePane = 1
	s.relayout()

	lsLines := []string{
		"$ ls",
		"Makefile   assets  cmd     dist  docs",
		"README.md  go.mod  go.sum  internal",
		"scripts",
		"$ ",
	}
	writePaneText(t, s, 1, strings.Join(lsLines, "\r\n"))
	s.broadcast()

	paneRows := func(f protocol.Frame, paneID int) []string {
		for _, pr := range f.Panes {
			if pr.ID != paneID {
				continue
			}
			rows := make([]string, pr.H)
			for y := 0; y < pr.H; y++ {
				var sb strings.Builder
				for x := 0; x < pr.W; x++ {
					sb.WriteRune(cellAt(f, pr.X+x, pr.Y+y).Ch)
				}
				rows[y] = strings.TrimRight(sb.String(), " ")
			}
			return rows
		}
		t.Fatalf("pane %d not found in frame", paneID)
		return nil
	}

	origFrame := behaviorFrame(t, c)
	origRows := paneRows(origFrame, 1)
	if origRows[1] != lsLines[1] || origRows[2] != lsLines[2] {
		t.Fatalf("initial left pane rows = %q", origRows[:5])
	}

	// Shrink left pane repeatedly with keyboard resize (commits each step to VT)
	// until it reaches minimum width, then enlarge it back to its original size.
	origWidth := origFrame.Panes[0].W
	for range 15 {
		s.handleClientMessage(clientMsg{c, protocol.ActionResizePane{Direction: protocol.DirLeft, Delta: 2}})
	}
	shrunk := behaviorFrame(t, c)
	if shrunk.Panes[0].W >= origWidth {
		t.Fatalf("left pane did not shrink: width=%d, orig=%d", shrunk.Panes[0].W, origWidth)
	}
	for range 15 {
		s.handleClientMessage(clientMsg{c, protocol.ActionResizePane{Direction: protocol.DirRight, Delta: 2}})
	}
	// Restore exact original width if step size overshot.
	for {
		curW := behaviorFrame(t, c).Panes[0].W
		if curW == origWidth {
			break
		}
		dir := protocol.DirLeft
		if curW < origWidth {
			dir = protocol.DirRight
		}
		s.handleClientMessage(clientMsg{c, protocol.ActionResizePane{Direction: dir, Delta: 1}})
	}

	restored := behaviorFrame(t, c)
	gotRows := paneRows(restored, 1)
	for i, want := range []string{"$ ls", lsLines[1], lsLines[2], lsLines[3], "$"} {
		if gotRows[i] != want {
			t.Errorf("row %d after shrink+enlarge = %q, want %q (all rows: %q)", i, gotRows[i], want, gotRows)
		}
	}
	if restored.CursorX != origFrame.CursorX || restored.CursorY != origFrame.CursorY {
		t.Errorf("cursor after shrink+enlarge = (%d,%d), want (%d,%d)", restored.CursorX, restored.CursorY, origFrame.CursorX, origFrame.CursorY)
	}

	// Also test committed mouse drag shrink followed by committed drag enlarge.
	splitterID := restored.Splitters[0].ID
	s.handleClientMessage(clientMsg{c, protocol.ActionDragStart{Splitter: splitterID}})
	s.handleClientMessage(clientMsg{c, protocol.ActionDragUpdate{Splitter: splitterID, Delta: -25}})
	s.handleClientMessage(clientMsg{c, protocol.ActionDragEnd{Splitter: splitterID}})

	s.handleClientMessage(clientMsg{c, protocol.ActionDragStart{Splitter: splitterID}})
	s.handleClientMessage(clientMsg{c, protocol.ActionDragUpdate{Splitter: splitterID, Delta: 25}})
	s.handleClientMessage(clientMsg{c, protocol.ActionDragEnd{Splitter: splitterID}})

	afterDrag := behaviorFrame(t, c)
	gotDragRows := paneRows(afterDrag, 1)
	for i, want := range []string{"$ ls", lsLines[1], lsLines[2], lsLines[3], "$"} {
		if gotDragRows[i] != want {
			t.Errorf("row %d after drag shrink+enlarge = %q, want %q (all rows: %q)", i, gotDragRows[i], want, gotDragRows)
		}
	}
}

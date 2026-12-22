package protocol

import (
	"bytes"
	"encoding/gob"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type focusActionTarget struct {
	ActionTarget
	x, y       int
	wheelDelta int
	selStartX  int
	selStartY  int
	selUpdateX int
	selUpdateY int
}

func (t *focusActionTarget) Focus(x, y int) {
	t.x, t.y = x, y
}

func (t *focusActionTarget) Wheel(delta int) {
	t.wheelDelta = delta
}

func (t *focusActionTarget) SelectStart(x, y int) {
	t.selStartX, t.selStartY = x, y
}

func (t *focusActionTarget) SelectUpdate(x, y int) {
	t.selUpdateX, t.selUpdateY = x, y
}

func TestRegisteredActionDecodesAndDispatches(t *testing.T) {
	var wire bytes.Buffer
	codec := &Codec{enc: gob.NewEncoder(&wire), dec: gob.NewDecoder(&wire)}
	if err := codec.Send(&ActionFocus{X: 4, Y: 7}); err != nil {
		t.Fatal(err)
	}
	action, err := codec.Recv()
	if err != nil {
		t.Fatal(err)
	}
	target := &focusActionTarget{}
	DispatchAction(target, action, true)
	if target.x != 0 || target.y != 0 {
		t.Fatal("focus changed on a frozen window")
	}
	DispatchAction(target, action, false)
	if target.x != 4 || target.y != 7 {
		t.Fatalf("focus = (%d, %d), want (4, 7)", target.x, target.y)
	}

	// Read-only wheel and selection actions dispatch even when frozen.
	DispatchAction(target, ActionWheel{Delta: -3}, true)
	DispatchAction(target, ActionSelectStart{X: 2, Y: 5}, true)
	DispatchAction(target, ActionSelectUpdate{X: 8, Y: 6}, true)
	if target.wheelDelta != -3 || target.selStartX != 2 || target.selStartY != 5 || target.selUpdateX != 8 || target.selUpdateY != 6 {
		t.Fatalf("frozen read-only actions not dispatched: %+v", target)
	}
}

func TestDecodeLegacyAttach(t *testing.T) {
	// These streams were captured with the unversioned codec at e8fc5bf.
	for _, tt := range []struct {
		file string
		want []any
	}{
		{"legacy-client.gob", []any{
			Hello{Term: "xterm-256color", Cols: 80, Rows: 24},
			Input{Data: []byte("echo legacy\n")},
		}},
		{"legacy-server.gob", []any{
			Welcome{Cols: 80, Rows: 24},
			Frame{Full: true, Cols: 80, Rows: 24, Cells: []Cell{{Row: 1, Col: 1, Ch: 'Q'}}, Tabs: []Tab{{Index: 0, Name: "shell", Active: true}}},
		}},
	} {
		t.Run(tt.file, func(t *testing.T) {
			f, err := os.Open(filepath.Join("testdata", tt.file))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			codec := &Codec{dec: gob.NewDecoder(f)}
			for _, want := range tt.want {
				got, err := codec.Recv()
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("decoded %#v, %v; want %#v", got, err, want)
				}
			}
			if _, err := codec.Recv(); !errors.Is(err, io.EOF) {
				t.Fatalf("end of stream = %v, want EOF", err)
			}
		})
	}
}

func TestRoundTrip(t *testing.T) {
	msgs := []interface{}{
		Hello{Term: "xterm-256color", Cols: 120, Rows: 40, Control: true},
		Input{Data: []byte{0x01, 'c', 0xff, 0x1b}},
		Resize{Cols: 100, Rows: 30},
		Detach{},
		Shutdown{},
		InfoRequest{},
		ActionFocus{X: 5, Y: 7},
		ActionSelectWindow{Index: 3},
		ActionNewWindow{},
		ActionSplit{Vertical: true},
		ActionSplitAuto{},
		ActionKillPane{},
		ActionNextWindow{},
		ActionPrevWindow{},
		ActionCyclePane{},
		ActionToggleZoom{},
		ActionTogglePaneZoom{PaneID: 7},
		ActionResizePane{Direction: DirRight, Delta: 3},
		ActionDragStart{Splitter: 7},
		ActionDragUpdate{Splitter: 7, Delta: -2},
		ActionDragEnd{Splitter: 7},
		ActionWindowDragStart{Index: 2, Slot: 1},
		ActionWindowDragUpdate{Slot: 3},
		ActionWindowDragEnd{Slot: 3},
		ActionWindowDragCancel{},
		ActionWheel{Delta: -3},
		ActionSelectStart{X: 4, Y: 5},
		ActionSelectUpdate{X: 10, Y: 6},
		ActionMovePanePreview{PaneID: 3, TargetWindow: 1},
		ActionMovePanePreview{PaneID: 3, TargetWindow: MoveTargetNone},
		ActionMovePaneCommit{PaneID: 3, TargetWindow: MoveTargetNew},
		ActionMovePaneCancel{},
		Welcome{Cols: 120, Rows: 40},
		Frame{
			Full: true, Cols: 2, Rows: 1,
			Cells: []Cell{
				{Row: 0, Col: 0, Ch: 'A', FG: 1, BG: 2, Style: StyleBold | StyleReverse},
				{Row: 0, Col: 1, Ch: 'B', FG: RGBColor(18, 52, 86), BG: ColorDefault},
			},
			CursorX: 1, CursorY: 0, CursorVisible: true,
			CursorShape: CursorShapeBar, CursorBlink: true,
			Panes:              []PaneRect{{ID: 1, Number: 4, X: 0, Y: 0, W: 2, H: 1, Active: true, Zoomed: true}},
			Splitters:          []Splitter{{ID: 9, X: 1, Y: 0, Len: 1, Vertical: true}},
			Tabs:               []Tab{{Index: 0, Start: 0, End: 5, Name: "bash", Active: true, Zoomed: true}},
			HasNewWindowButton: true,
			NewWindowStart:     77,
			NewWindowEnd:       80,
			HasSplitPaneButton: true,
			SplitPaneStart:     73,
			SplitPaneEnd:       76,
		},
		Notice{Text: "hello"},
		Clipboard{Text: "copied text\nsecond line"},
		Goodbye{Reason: "detached"},
		SessionInfo{Name: "work", Windows: 2, Panes: 3, Clients: 1, CreatedAt: 1700000000, Version: "v0.2.0", PID: 4242, Features: []string{FeatureRestart}},
		SwitchSession{Name: "work", Create: true},
	}

	for i, want := range msgs {
		serverSide, clientSide := net.Pipe()
		defer serverSide.Close()
		defer clientSide.Close()

		senc, srecv := NewCodec(serverSide), NewCodec(serverSide)
		_ = srecv

		errCh := make(chan error, 1)
		go func() {
			defer clientSide.Close()
			bdec := NewCodec(clientSide)
			got, err := bdec.Recv()
			if err != nil {
				errCh <- err
				return
			}
			if !reflect.DeepEqual(got, want) {
				errCh <- &mismatchError{got: got, want: want}
				return
			}
			errCh <- nil
		}()

		if err := senc.Send(want); err != nil {
			t.Fatalf("msg %d: send: %v", i, err)
		}
		if err := <-errCh; err != nil {
			t.Fatalf("msg %d (%T): %v", i, want, err)
		}
	}
}

func TestRGBColor(t *testing.T) {
	want := ColorRGBFlag | 0x123456
	if got := RGBColor(0x12, 0x34, 0x56); got != want {
		t.Fatalf("RGBColor = %#x, want %#x", got, want)
	}
	// Components are bytes; out-of-range values must not spill into the flag.
	if got := RGBColor(0x112, 0x234, 0x356); got != want {
		t.Fatalf("RGBColor with oversized components = %#x, want %#x", got, want)
	}
}

func TestKeyEventRequiresCapability(t *testing.T) {
	ev := KeyEvent{Key: KeyEnter, Mods: ModShift}

	// Without CapKeyEvent, sending or receiving KeyEvent must fail.
	var wire bytes.Buffer
	plain := &Codec{enc: gob.NewEncoder(&wire), dec: gob.NewDecoder(&wire)}
	if err := plain.Send(ev); err == nil {
		t.Fatal("Send(KeyEvent) succeeded without CapKeyEvent")
	}

	// Negotiating CurrentVersion enables CapKeyEvent on both ends.
	hello := ClientHello(Hello{Term: "xterm-256color", Cols: 80, Rows: 24})
	welcome := Negotiate(hello)
	caps, err := hello.AcceptWelcome(welcome)
	if err != nil {
		t.Fatalf("AcceptWelcome: %v", err)
	}
	if caps&CapKeyEvent == 0 {
		t.Fatalf("negotiated capabilities = %#x, missing CapKeyEvent", caps)
	}

	wire.Reset()
	capable := &Codec{enc: gob.NewEncoder(&wire), dec: gob.NewDecoder(&wire)}
	capable.SetCapabilities(caps)
	if err := capable.Send(ev); err != nil {
		t.Fatalf("Send(KeyEvent): %v", err)
	}
	got, err := capable.Recv()
	if err != nil {
		t.Fatalf("Recv(KeyEvent): %v", err)
	}
	if got != ev {
		t.Fatalf("decoded KeyEvent = %+v, want %+v", got, ev)
	}
}

func TestPasteRequiresCapability(t *testing.T) {
	msg := Paste{Data: []byte("one\rtwo")}

	var wire bytes.Buffer
	plain := &Codec{enc: gob.NewEncoder(&wire), dec: gob.NewDecoder(&wire)}
	if err := plain.Send(msg); err == nil {
		t.Fatal("Send(Paste) succeeded without CapPaste")
	}

	hello := ClientHello(Hello{Term: "xterm-256color", Cols: 80, Rows: 24})
	welcome := Negotiate(hello)
	caps, err := hello.AcceptWelcome(welcome)
	if err != nil {
		t.Fatalf("AcceptWelcome: %v", err)
	}
	if caps&CapPaste == 0 {
		t.Fatalf("negotiated capabilities = %#x, missing CapPaste", caps)
	}

	wire.Reset()
	capable := &Codec{enc: gob.NewEncoder(&wire), dec: gob.NewDecoder(&wire)}
	capable.SetCapabilities(caps)
	if err := capable.Send(msg); err != nil {
		t.Fatalf("Send(Paste): %v", err)
	}
	got, err := capable.Recv()
	if err != nil {
		t.Fatalf("Recv(Paste): %v", err)
	}
	if !reflect.DeepEqual(got, msg) {
		t.Fatalf("decoded Paste = %#v, want %#v", got, msg)
	}
}

func TestControlMessagesRequireCapability(t *testing.T) {
	msgs := []interface{}{
		RestartRequest{},
		Restarting{},
		Restarting{Error: "frozen windows"},
		Restarting{Name: "work"},
		RenameRequest{OldName: "default", PID: 42, NewName: "work"},
		RenameResult{Name: "work"},
		RenameResult{Error: "occupied"},
	}
	for _, msg := range msgs {
		var wire bytes.Buffer
		plain := &Codec{enc: gob.NewEncoder(&wire), dec: gob.NewDecoder(&wire)}
		required := CapRestart
		switch msg.(type) {
		case RenameRequest, RenameResult:
			required = CapRename
		}
		plain.SetCapabilities((CapRestart | CapRename) &^ required)
		if err := plain.Send(msg); err == nil {
			t.Fatalf("Send(%T) succeeded without required capability", msg)
		}

		hello := ClientHello(Hello{Control: true, Term: "xterm-256color", Cols: 80, Rows: 24})
		welcome := Negotiate(hello)
		caps, err := hello.AcceptWelcome(welcome)
		if err != nil {
			t.Fatalf("AcceptWelcome: %v", err)
		}
		if caps&required == 0 {
			t.Fatalf("negotiated capabilities = %#x, missing %x", caps, required)
		}

		wire.Reset()
		capable := &Codec{enc: gob.NewEncoder(&wire), dec: gob.NewDecoder(&wire)}
		capable.SetCapabilities(caps)
		if err := capable.Send(msg); err != nil {
			t.Fatalf("Send(%T): %v", msg, err)
		}
		got, err := capable.Recv()
		if err != nil {
			t.Fatalf("Recv(%T): %v", msg, err)
		}
		if !reflect.DeepEqual(got, msg) {
			t.Fatalf("decoded %T = %#v, want %#v", msg, got, msg)
		}
	}
}

type mismatchError struct {
	got, want interface{}
}

func (e *mismatchError) Error() string {
	return "round-trip mismatch"
}

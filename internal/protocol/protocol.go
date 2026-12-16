// Package protocol defines the wire format spoken between qmm clients and
// the qmm session server over the Unix domain socket. Messages are Go
// values encoded with encoding/gob.
package protocol

import (
	"encoding/gob"
	"fmt"
	"net"
	"reflect"
	"sync"
)

// Direction for pane-resize actions.
const (
	DirUp uint8 = iota
	DirDown
	DirLeft
	DirRight
)

// Native cursor shapes. Zero is the steady block default for frames created
// by older callers or tests that omit the cursor style fields.
const (
	CursorShapeBlock uint8 = iota
	CursorShapeUnderline
	CursorShapeBar
)

// Cell style bit flags.
const (
	StyleBold uint8 = 1 << iota
	StyleItalic
	StyleUnderline
	StyleBlink
	StyleReverse
)

// Cell color encodings. Palette indexes 0-255 refer to the xterm palette;
// ColorRGBFlag marks a 24-bit RGB value packed as 0xRRGGBB.
const (
	ColorDefault int32 = -1
	ColorRGBFlag int32 = 1 << 24
)

// RGBColor encodes a 24-bit RGB color for a Cell foreground or background.
func RGBColor(r, g, b int32) int32 {
	return ColorRGBFlag | (r&0xff)<<16 | (g&0xff)<<8 | (b & 0xff)
}

// ---------------------------------------------------------------------------
// client -> server messages
// ---------------------------------------------------------------------------

// Hello is the first message sent by a client after connecting.
type Hello struct {
	Term            string
	Cols            int
	Rows            int
	ProtocolVersion uint16
	Capabilities    Capabilities
	// Control marks a control-only connection (for example qmm restart). It
	// bypasses attach state: the server does not register a client, apply the
	// size policy, or consume startup warnings.
	Control bool
}

// Input carries raw bytes typed by the user destined for the active pane.
// The server runs its own prefix-key state machine over this stream.
type Input struct {
	Data []byte
}

// Paste carries pasted bytes from a host-terminal bracketed paste so the
// server can deliver them directly without triggering prefix or overlay
// shortcuts and wrap them in DEC mode 2004 brackets when the active pane
// requests bracketed paste.
type Paste struct {
	Data []byte
}

// Resize is sent when the client terminal changes size.
type Resize struct {
	Cols int
	Rows int
}

// Detach asks the server to detach this client (equivalent of prefix+d).
type Detach struct{}

// Shutdown asks the server to terminate the whole session (qmm kill-server).
type Shutdown struct{}

// InfoRequest asks a running session server for its SessionInfo without
// attaching as a client. Like Shutdown, it is accepted before Hello.
type InfoRequest struct{}

// ActionFocus requests keyboard focus on the pane containing cell (X, Y).
type ActionFocus struct {
	X, Y int
}

// ActionSelectWindow requests switching to window Index.
type ActionSelectWindow struct {
	Index int
}

// ActionNewWindow opens a new window.
type ActionNewWindow struct{}

// ActionSplitAuto splits the active pane; the server picks the direction
// from the pane's aspect ratio (taller than wide splits top/bottom).
type ActionSplitAuto struct{}

// ActionSplit splits the active pane (Vertical: divider is a vertical line).
type ActionSplit struct {
	Vertical bool
}

// ActionKillPane kills the active pane.
type ActionKillPane struct{}

// ActionNextWindow / ActionPrevWindow switch windows.
type ActionNextWindow struct{}
type ActionPrevWindow struct{}

// ActionCyclePane focuses the next pane in tree order.
type ActionCyclePane struct{}

// ActionToggleZoom toggles zoom on the active pane.
type ActionToggleZoom struct{}

// ActionTogglePaneZoom toggles zoom for a pane selected by a mouse
// double-click. The pane is focused before it becomes the floating overlay.
type ActionTogglePaneZoom struct {
	PaneID int
}

// ActionResizePane grows/shrinks the active pane in Direction by Delta cells.
type ActionResizePane struct {
	Direction uint8
	Delta     int
}

// ActionDragStart begins a border drag on the split identified by Splitter.
type ActionDragStart struct {
	Splitter int
}

// ActionDragUpdate moves a splitter by Delta cells since the previous event.
// Positive deltas move the divider down/right.
type ActionDragUpdate struct {
	Splitter int
	Delta    int
}

// ActionDragEnd finishes a border drag.
type ActionDragEnd struct {
	Splitter int
}

// ActionWindowDragStart begins a status-bar tab drag. Index identifies the
// source window in the client's current frame; Slot is the initial insertion
// boundary in the visible tab order.
type ActionWindowDragStart struct {
	Index int
	Slot  int
}

// ActionWindowDragUpdate moves the insertion marker to Slot.
type ActionWindowDragUpdate struct {
	Slot int
}

// ActionWindowDragEnd commits the tab drag at Slot.
type ActionWindowDragEnd struct {
	Slot int
}

// ActionWindowDragCancel abandons a tab drag without changing the order.
type ActionWindowDragCancel struct{}

// ActionWheel reports mouse wheel steps. Delta is negative for wheel-up and
// positive for wheel-down. The server routes the steps to the current view.
type ActionWheel struct {
	Delta int
}

// ActionSelectStart begins a mouse text selection anchored at cell (X, Y) in
// screen coordinates. Sent when a drag crosses into a different cell than the
// one the press started in. The server snapshots the pane under the pointer
// into a non-modal selection view and starts a character-wise selection there;
// no copy mode is opened and no other input is captured.
type ActionSelectStart struct {
	X, Y int
}

// ActionSelectUpdate extends an in-progress mouse selection to cell (X, Y) in
// screen coordinates. Sent for every pointer motion event while a selection
// drag is active.
type ActionSelectUpdate struct {
	X, Y int
}

// Sentinel target window values for pane-move actions.
const (
	// MoveTargetPane selects a same-window swap with TargetPane.
	MoveTargetPane = -3
	// MoveTargetNone indicates no drop target is currently hovered.
	MoveTargetNone = -2
	// MoveTargetNew indicates a drop target that creates a new window.
	MoveTargetNew = -1
)

// ActionMovePanePreview updates the per-client preview of dragging PaneID onto
// TargetWindow (an existing window index, MoveTargetNew, or MoveTargetNone).
type ActionMovePanePreview struct {
	PaneID       int
	TargetWindow int
	TargetPane   int // Used only with MoveTargetPane.
}

// ActionMovePaneCommit drops PaneID into TargetWindow, mutating the session.
type ActionMovePaneCommit struct {
	PaneID       int
	TargetWindow int
	TargetPane   int // Used only with MoveTargetPane.
}

// ActionMovePaneCancel aborts an in-progress mouse pane-move preview without
// modifying the session.
type ActionMovePaneCancel struct{}

// ---------------------------------------------------------------------------
// server -> client messages
// ---------------------------------------------------------------------------

// Welcome is sent in reply to Hello.
type Welcome struct {
	Cols            int // effective (minimum) session size
	Rows            int
	ProtocolVersion uint16
	Capabilities    Capabilities
	ProtocolError   string
}

// Cell describes one terminal cell. FG/BG are ColorDefault for the terminal
// default, an xterm palette index 0-255, or ColorRGBFlag plus a 24-bit RGB
// value (as produced by RGBColor). URL and URLID carry optional OSC 8
// hyperlink metadata (empty for ordinary cells).
type Cell struct {
	Row, Col int
	Ch       rune
	FG, BG   int32
	Style    uint8
	URL      string
	URLID    string
}

// PaneRect describes where a pane is rendered on screen (for client hit-testing).
// Number is the pane's zero-based index within its window, as shown by
// prefix+q. Zoomed marks the floating overlay in a zoomed window; the
// underlying split panes are also reported so they remain visible
// double-click targets.
type PaneRect struct {
	ID         int
	Number     int
	X, Y, W, H int
	Active     bool
	Zoomed     bool
}

// Splitter describes an internal divider between panes (for drag-resize).
type Splitter struct {
	ID       int
	X, Y     int
	Len      int
	Vertical bool
}

// Tab describes one entry in the status-bar window list.
type Tab struct {
	Index      int
	Start, End int // inclusive-exclusive column range on the status row
	Name       string
	Active     bool
	Zoomed     bool
	Frozen     bool
}

// Frame carries screen updates. When Full is true, Cells covers the whole
// screen and the client should clear before drawing.
type Frame struct {
	Full          bool
	Cols, Rows    int
	Cells         []Cell
	CursorX       int
	CursorY       int
	CursorVisible bool
	CursorShape   uint8
	CursorBlink   bool
	Panes         []PaneRect
	Splitters     []Splitter
	Tabs          []Tab
	// HasNewWindowButton reports a clickable "[+]" new-window button pinned
	// right on the status row. NewWindowStart/End is its inclusive-exclusive
	// column range. Older servers omit it; older clients ignore it.
	HasNewWindowButton bool
	NewWindowStart     int
	NewWindowEnd       int
	// HasSplitPaneButton reports a clickable "[⧉]" split-pane button pinned
	// on the status row just left of the new-window button. SplitPaneStart/End
	// is its inclusive-exclusive column range. Older servers omit it; older
	// clients ignore it.
	HasSplitPaneButton bool
	SplitPaneStart     int
	SplitPaneEnd       int
}

// Notice is a transient message for the client to surface (e.g. ring the bell).
type Notice struct {
	Text string
}

// Clipboard asks the client to put Text in the host terminal's clipboard via
// OSC 52. It is sent only to the client that made the copy selection.
type Clipboard struct {
	Text string
}

// Goodbye is sent before the server closes the connection.
type Goodbye struct {
	Reason string
}

// SessionInfo describes a running session daemon in reply to InfoRequest.
type SessionInfo struct {
	Name      string
	Windows   int
	Panes     int
	Clients   int
	CreatedAt int64
	Version   string
	PID       int
	// Features lists optional server capabilities so clients can detect
	// support (for example FeatureRestart) before sending a control request.
	Features []string
}

// SwitchSession instructs an attached client to disconnect from the current
// session and switch to Name (spawning a fresh session first when Create is
// true).
type SwitchSession struct {
	Name   string
	Create bool
}

// Codec wraps a net.Conn with gob encoding. Reads are unsynchronised (one
// goroutine); writes are serialised with a mutex.
type Codec struct {
	enc          *gob.Encoder
	dec          *gob.Decoder
	wmu          sync.Mutex
	capabilities Capabilities
}

// NewCodec returns a Codec wrapping conn.
func NewCodec(conn net.Conn) *Codec {
	return &Codec{enc: gob.NewEncoder(conn), dec: gob.NewDecoder(conn)}
}

// SetCapabilities sets the negotiated capabilities before application I/O starts.
func (c *Codec) SetCapabilities(caps Capabilities) {
	c.capabilities = caps
}

// Capabilities reports the extensions available on this connection.
func (c *Codec) Capabilities() Capabilities {
	return c.capabilities
}

// Send encodes and writes a single message.
func (c *Codec) Send(msg interface{}) error {
	if err := c.checkCapability(reflect.TypeOf(msg)); err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	// Encode the interface pointer so gob transmits the concrete type's
	// registered name; decoding happens into an interface value too.
	return c.enc.Encode(&msg)
}

// Recv reads the next message. Callers may type-assert the result to any of
// the concrete message types declared in this package.
func (c *Codec) Recv() (interface{}, error) {
	var msg interface{}
	if err := c.dec.Decode(&msg); err != nil {
		return nil, fmt.Errorf("protocol: decode: %w", err)
	}
	typ := reflect.TypeOf(msg)
	if err := c.checkCapability(typ); err != nil {
		return nil, err
	}
	if typ != nil && typ.Kind() == reflect.Pointer {
		value := reflect.ValueOf(msg)
		if _, registered := wireMessages[typ.Elem()]; registered && !value.IsNil() {
			msg = value.Elem().Interface()
		}
	}
	return msg, nil
}

func (c *Codec) checkCapability(typ reflect.Type) error {
	if typ != nil && typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if required := wireMessages[typ].requires; c.capabilities&required != required {
		return fmt.Errorf("protocol: %v requires capabilities %#x", typ, required)
	}
	return nil
}

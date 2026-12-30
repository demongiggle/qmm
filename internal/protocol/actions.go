package protocol

import (
	"encoding/gob"
	"reflect"
)

// ActionTarget is the server's set of terminal actions. Wire messages map to
// these operations in the registry below, independently of session storage.
type ActionTarget interface {
	Focus(x, y int)
	SelectWindow(index int)
	NewWindow()
	Split(vertical bool)
	SplitAuto()
	KillPane()
	CycleWindow(delta int)
	CyclePane()
	ToggleZoom()
	TogglePaneZoom(paneID int)
	ResizePane(direction uint8, delta int)
	DragStart(splitter int)
	DragUpdate(splitter, delta int)
	DragEnd(splitter int)
	WindowDragStart(index, slot int)
	WindowDragUpdate(slot int)
	WindowDragEnd(slot int)
	WindowDragCancel()
	Wheel(delta int)
	SelectStart(x, y int)
	SelectUpdate(x, y int)
	MovePanePreview(paneID, targetWindow, targetPane int)
	MovePaneCommit(paneID, targetWindow, targetPane int)
	MovePaneCancel()
}

type wireMessage struct {
	action            func(ActionTarget, any)
	allowedWhenFrozen bool
	requires          Capabilities
}

var (
	wireMessages          = make(map[reflect.Type]wireMessage)
	supportedCapabilities Capabilities
)

func registerMessage(msg any, entry wireMessage) {
	// Keep the original gob names so unversioned peers can still decode them.
	gob.Register(msg)
	wireMessages[reflect.TypeOf(msg)] = entry
	supportedCapabilities |= entry.requires
}

func registerAction[T any](dispatch func(ActionTarget, T), allowedWhenFrozen bool, requires Capabilities) {
	var msg T
	registerMessage(msg, wireMessage{
		action:            func(target ActionTarget, payload any) { dispatch(target, payload.(T)) },
		allowedWhenFrozen: allowedWhenFrozen,
		requires:          requires,
	})
}

func init() {
	for _, msg := range []any{
		Hello{}, Input{}, Resize{}, Detach{}, Shutdown{}, InfoRequest{},
		Welcome{}, Frame{}, Notice{}, Clipboard{}, Goodbye{}, SessionInfo{}, SwitchSession{},
	} {
		registerMessage(msg, wireMessage{})
	}
	registerMessage(KeyEvent{}, wireMessage{requires: CapKeyEvent})
	registerMessage(Paste{}, wireMessage{requires: CapPaste})
	registerMessage(RestartRequest{}, wireMessage{requires: CapRestart})
	registerMessage(Restarting{}, wireMessage{requires: CapRestart})
	registerMessage(PaneRequest{}, wireMessage{requires: CapPaneControl})
	registerMessage(PaneResult{}, wireMessage{requires: CapPaneControl})
	registerMessage(RenameRequest{}, wireMessage{requires: CapRename})
	registerMessage(RenameResult{}, wireMessage{requires: CapRename})

	// Each action is registered here for both the codec and server dispatch.
	registerAction(func(t ActionTarget, m ActionFocus) { t.Focus(m.X, m.Y) }, false, 0)
	registerAction(func(t ActionTarget, m ActionSelectWindow) { t.SelectWindow(m.Index) }, true, 0)
	registerAction(func(t ActionTarget, _ ActionNewWindow) { t.NewWindow() }, true, 0)
	registerAction(func(t ActionTarget, m ActionSplit) { t.Split(m.Vertical) }, false, 0)
	registerAction(func(t ActionTarget, _ ActionSplitAuto) { t.SplitAuto() }, false, 0)
	registerAction(func(t ActionTarget, _ ActionKillPane) { t.KillPane() }, false, 0)
	registerAction(func(t ActionTarget, _ ActionNextWindow) { t.CycleWindow(1) }, true, 0)
	registerAction(func(t ActionTarget, _ ActionPrevWindow) { t.CycleWindow(-1) }, true, 0)
	registerAction(func(t ActionTarget, _ ActionCyclePane) { t.CyclePane() }, false, 0)
	registerAction(func(t ActionTarget, _ ActionToggleZoom) { t.ToggleZoom() }, false, 0)
	registerAction(func(t ActionTarget, m ActionTogglePaneZoom) { t.TogglePaneZoom(m.PaneID) }, false, 0)
	registerAction(func(t ActionTarget, m ActionResizePane) { t.ResizePane(m.Direction, m.Delta) }, false, 0)
	registerAction(func(t ActionTarget, m ActionDragStart) { t.DragStart(m.Splitter) }, false, 0)
	registerAction(func(t ActionTarget, m ActionDragUpdate) { t.DragUpdate(m.Splitter, m.Delta) }, false, 0)
	registerAction(func(t ActionTarget, m ActionDragEnd) { t.DragEnd(m.Splitter) }, false, 0)
	registerAction(func(t ActionTarget, m ActionWindowDragStart) { t.WindowDragStart(m.Index, m.Slot) }, false, 0)
	registerAction(func(t ActionTarget, m ActionWindowDragUpdate) { t.WindowDragUpdate(m.Slot) }, false, 0)
	registerAction(func(t ActionTarget, m ActionWindowDragEnd) { t.WindowDragEnd(m.Slot) }, false, 0)
	registerAction(func(t ActionTarget, _ ActionWindowDragCancel) { t.WindowDragCancel() }, false, 0)
	registerAction(func(t ActionTarget, m ActionWheel) { t.Wheel(m.Delta) }, true, 0)
	registerAction(func(t ActionTarget, m ActionSelectStart) { t.SelectStart(m.X, m.Y) }, true, 0)
	registerAction(func(t ActionTarget, m ActionSelectUpdate) { t.SelectUpdate(m.X, m.Y) }, true, 0)
	registerAction(func(t ActionTarget, m ActionMovePanePreview) {
		t.MovePanePreview(m.PaneID, m.TargetWindow, m.TargetPane)
	}, false, 0)
	registerAction(func(t ActionTarget, m ActionMovePaneCommit) { t.MovePaneCommit(m.PaneID, m.TargetWindow, m.TargetPane) }, false, 0)
	registerAction(func(t ActionTarget, _ ActionMovePaneCancel) { t.MovePaneCancel() }, false, 0)
}

// DispatchAction applies a registered action after the server routes input
// through its overlays. Frozen windows permit only navigation, creation, and
// read-only scroll/selection actions.
func DispatchAction(target ActionTarget, msg any, frozen bool) {
	entry := wireMessages[reflect.TypeOf(msg)]
	if entry.action != nil && (!frozen || entry.allowedWhenFrozen) {
		entry.action(target, msg)
	}
}

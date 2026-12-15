package server

import "github.com/demongiggle/qmm/internal/layout"

type actionTarget struct {
	s *Server
	c *clientConn
}

func (a actionTarget) Focus(x, y int) {
	a.s.focusAt(x, y)
}

func (a actionTarget) SelectWindow(index int) {
	a.s.selectWindow(index)
}

func (a actionTarget) NewWindow() {
	a.s.newWindow()
}

func (a actionTarget) Split(vertical bool) {
	axis := layout.Horizontal
	if vertical {
		axis = layout.Vertical
	}
	a.s.splitActive(axis)
}

func (a actionTarget) SplitAuto() {
	a.s.splitAuto()
}

func (a actionTarget) KillPane() {
	a.s.requestKillActivePane(a.c)
}

func (a actionTarget) CycleWindow(delta int) {
	a.s.cycleWindow(delta)
}

func (a actionTarget) CyclePane() {
	a.s.cyclePane()
}

func (a actionTarget) ToggleZoom() {
	a.s.toggleZoom()
}

func (a actionTarget) TogglePaneZoom(paneID int) {
	a.s.togglePaneZoom(paneID)
}

func (a actionTarget) ResizePane(direction uint8, delta int) {
	a.s.resizePane(direction, delta)
}

func (a actionTarget) DragStart(splitter int) {
	a.s.dragStart(a.c, splitter)
}

func (a actionTarget) DragUpdate(splitter, delta int) {
	a.s.dragUpdate(a.c, splitter, delta)
}

func (a actionTarget) DragEnd(splitter int) {
	a.s.dragEnd(a.c, splitter)
}

func (a actionTarget) WindowDragStart(index, slot int) {
	a.s.windowDragStart(a.c, index, slot)
}

func (a actionTarget) WindowDragUpdate(slot int) {
	a.s.windowDragUpdate(a.c, slot)
}

func (a actionTarget) WindowDragEnd(slot int) {
	a.s.windowDragEnd(a.c, slot)
}

func (a actionTarget) WindowDragCancel() {
	a.s.windowDragCancel(a.c)
}

func (a actionTarget) Wheel(delta int) {
	a.s.handleWheel(a.c, delta)
}

func (a actionTarget) SelectStart(x, y int) {
	a.s.handleSelectStart(a.c, x, y)
}

func (a actionTarget) SelectUpdate(x, y int) {
	a.s.handleSelectUpdate(a.c, x, y)
}

func (a actionTarget) MovePanePreview(paneID, targetWindow, targetPane int) {
	a.s.handleMovePanePreview(a.c, paneID, targetWindow, targetPane)
}

func (a actionTarget) MovePaneCommit(paneID, targetWindow, targetPane int) {
	a.s.handleMovePaneCommit(a.c, paneID, targetWindow, targetPane)
}

func (a actionTarget) MovePaneCancel() {
	a.s.handleMovePaneCancel(a.c)
}

package protocol

const CapPaneControl Capabilities = 1 << 4
const FeaturePaneControl = "pane-control"

// PaneRequest is a single control operation. Window and Pane use -1 for
// the active selection. Name and PID guard against session replacement.
type PaneRequest struct {
	Name         string
	PID          int
	Window, Pane int
	Action       string
	Input        []byte
	Start        int
	SideBySide   bool
	WindowName   string
}

type PaneResult struct {
	Output string
	Error  string
}

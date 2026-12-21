package protocol

// CapRename also promises to honor Restarting.Name after a live rename.
const CapRename Capabilities = 1 << 3
const FeatureRename = "rename"

// RenameRequest identifies the daemon observed before opening the control connection.
type RenameRequest struct {
	OldName string
	PID     int
	NewName string
}

type RenameResult struct {
	Name  string
	Error string
}

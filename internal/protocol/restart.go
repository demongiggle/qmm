package protocol

// CapRestart advertises support for the session restart control exchange.
const CapRestart Capabilities = 1 << 2

// FeatureRestart is reported in SessionInfo.Features by servers that understand
// RestartRequest and can snapshot a session before exiting for a restart.
const FeatureRestart = "restart"

// RestartRequest asks a session server to snapshot its windows and exit so a
// client can relaunch it. It is only accepted on a control-only connection.
type RestartRequest struct{}

// Restarting reports the result of a RestartRequest to a control connection,
// or tells the initiating attached client to reconnect after a restart. A
// non-empty Error means the server stayed running.
type Restarting struct {
	Name  string // current session name; empty for older servers
	Error string
}

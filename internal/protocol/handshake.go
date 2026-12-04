package protocol

import "fmt"

// CurrentVersion is the first protocol with negotiation. Zero denotes the
// original gob protocol, whose messages are the supported fallback.
const CurrentVersion uint16 = 1

// Capabilities is a bit set of optional extensions available after attach.
// The messages in the original gob protocol require no capabilities.
type Capabilities uint64

// ClientHello advertises this client's current protocol and registered extensions.
func ClientHello(hello Hello) Hello {
	hello.ProtocolVersion = CurrentVersion
	hello.Capabilities = supportedCapabilities
	return hello
}

// Negotiate returns the server's response to Hello, before setting its size.
func Negotiate(hello Hello) Welcome {
	switch hello.ProtocolVersion {
	case 0:
		return Welcome{}
	case CurrentVersion:
		return Welcome{ProtocolVersion: CurrentVersion, Capabilities: hello.Capabilities & supportedCapabilities}
	default:
		return Welcome{ProtocolVersion: CurrentVersion, ProtocolError: versionError("client", hello.ProtocolVersion).Error()}
	}
}

// AcceptWelcome validates the server's response and selects negotiated extensions.
func (hello Hello) AcceptWelcome(w Welcome) (Capabilities, error) {
	if w.ProtocolError != "" {
		return 0, fmt.Errorf("%s", w.ProtocolError)
	}
	switch w.ProtocolVersion {
	case 0:
		return 0, nil
	case CurrentVersion:
		return hello.Capabilities & w.Capabilities, nil
	default:
		return 0, versionError("server", w.ProtocolVersion)
	}
}

func versionError(peer string, version uint16) error {
	return fmt.Errorf("incompatible qmm protocol version %d on %s (local version %d); update qmm on both sides, then reattach or restart the detached session", version, peer, CurrentVersion)
}

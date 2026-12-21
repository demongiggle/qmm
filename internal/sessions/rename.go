package sessions

import (
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
)

// ControlHandshake negotiates extensions without registering an attached client.
// The caller owns the connection and its deadline.
func ControlHandshake(codec *protocol.Codec) error {
	hello := protocol.ClientHello(protocol.Hello{Control: true, Cols: 80, Rows: 24})
	if err := codec.Send(hello); err != nil {
		return fmt.Errorf("send control handshake: %w", err)
	}
	msg, err := codec.Recv()
	if err != nil {
		return fmt.Errorf("read control welcome: %w", err)
	}
	welcome, ok := msg.(protocol.Welcome)
	if !ok {
		return fmt.Errorf("unexpected control handshake reply %T", msg)
	}
	caps, err := hello.AcceptWelcome(welcome)
	if err != nil {
		return err
	}
	codec.SetCapabilities(caps)
	return nil
}

// Rename uses expectedPID from a selected menu row, or zero for a fresh CLI lookup.
func Rename(dir, oldName, newName string, expectedPID int) error {
	if err := ValidateName(oldName); err != nil {
		return err
	}
	if err := ValidateName(newName); err != nil {
		return err
	}
	sock, err := SocketPath(dir, oldName)
	if err != nil {
		return err
	}
	info, err := QueryInfo(sock, time.Second)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no qmm session %q running", oldName)
	}
	if err != nil {
		return fmt.Errorf("cannot reach session %q: %w", oldName, err)
	}
	if info.Name != oldName || expectedPID != 0 && expectedPID != info.PID {
		return fmt.Errorf("session %q was renamed or replaced", oldName)
	}
	if info.PID <= 0 || !slices.Contains(info.Features, protocol.FeatureRename) {
		return fmt.Errorf("session %q does not support rename; start it with a newer qmm", oldName)
	}
	conn, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return fmt.Errorf("cannot reach session %q: %w", oldName, err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	codec := protocol.NewCodec(conn)
	if err := ControlHandshake(codec); err != nil {
		return err
	}
	if codec.Capabilities()&protocol.CapRename == 0 {
		return errors.New("session does not support rename (missing rename capability)")
	}
	if err := codec.Send(protocol.RenameRequest{OldName: oldName, PID: info.PID, NewName: newName}); err != nil {
		return fmt.Errorf("send rename: %w", err)
	}
	msg, err := codec.Recv()
	if err != nil {
		return fmt.Errorf("wait for rename: %w", err)
	}
	result, ok := msg.(protocol.RenameResult)
	if !ok {
		return fmt.Errorf("unexpected rename reply %T", msg)
	}
	if result.Error != "" {
		return errors.New(result.Error)
	}
	if result.Name != newName {
		return fmt.Errorf("unexpected session name %q after rename", result.Name)
	}
	return nil
}

package client

import (
	"strings"
	"testing"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestHandleServerControlRestarting(t *testing.T) {
	req, reason, handled := handleServerControl(protocol.Restarting{})
	if !handled || req == nil || !req.Restart || reason != "" {
		t.Fatalf("empty Restarting = req:%+v reason:%q handled:%v, want restart request", req, reason, handled)
	}

	req, reason, handled = handleServerControl(protocol.Restarting{Name: "work"})
	if !handled || req == nil || !req.Restart || req.Name != "work" || reason != "" {
		t.Fatalf("renamed restart: %+v %q", req, reason)
	}
	req, reason, handled = handleServerControl(protocol.Restarting{Error: "thaw frozen windows before restarting the session"})
	if !handled || req != nil {
		t.Fatalf("failed Restarting = req:%+v handled:%v, want surfaced error", req, handled)
	}
	if !strings.Contains(reason, "thaw frozen windows") {
		t.Fatalf("failed Restarting reason = %q, want server error", reason)
	}

	req, reason, handled = handleServerControl(protocol.Goodbye{Reason: "session restarting"})
	if !handled || req != nil || reason != "session restarting" {
		t.Fatalf("Goodbye = req:%+v reason:%q handled:%v", req, reason, handled)
	}
	req, reason, handled = handleServerControl(protocol.SwitchSession{Name: "work", Create: true})
	if !handled || req == nil || req.Name != "work" || !req.Create || req.Restart || reason != "" {
		t.Fatalf("SwitchSession = req:%+v reason:%q handled:%v", req, reason, handled)
	}
}

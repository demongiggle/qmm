package vt10x

import (
	"testing"
)

func TestCSIParse(t *testing.T) {
	var csi csiEscape
	csi.reset()
	csi.buf = []byte("s")
	csi.parse()
	if csi.mode != 's' || csi.arg(0, 17) != 17 || len(csi.args) != 0 {
		t.Fatal("CSI parse mismatch")
	}

	csi.reset()
	csi.buf = []byte("31T")
	csi.parse()
	if csi.mode != 'T' || csi.arg(0, 0) != 31 || len(csi.args) != 1 {
		t.Fatal("CSI parse mismatch")
	}

	csi.reset()
	csi.buf = []byte("48;2f")
	csi.parse()
	if csi.mode != 'f' || csi.arg(0, 0) != 48 || csi.arg(1, 0) != 2 || len(csi.args) != 2 {
		t.Fatal("CSI parse mismatch")
	}

	csi.reset()
	csi.buf = []byte("?25l")
	csi.parse()
	if csi.mode != 'l' || csi.arg(0, 0) != 25 || csi.priv != true || csi.prefix != '?' || len(csi.args) != 1 {
		t.Fatal("CSI parse mismatch")
	}

	csi.reset()
	csi.buf = []byte(">4;2m")
	csi.parse()
	if csi.mode != 'm' || csi.prefix != '>' || csi.priv || len(csi.args) != 2 || csi.args[0] != 4 || csi.args[1] != 2 {
		t.Fatalf("CSI >4;2m parse mismatch: %+v", csi)
	}

	csi.reset()
	csi.buf = []byte("?u")
	csi.parse()
	if csi.mode != 'u' || csi.prefix != '?' || !csi.priv || len(csi.args) != 0 {
		t.Fatalf("CSI ?u parse mismatch: %+v", csi)
	}

	csi.reset()
	csi.buf = []byte("=5;2u")
	csi.parse()
	if csi.mode != 'u' || csi.prefix != '=' || csi.priv || len(csi.args) != 2 || csi.args[0] != 5 || csi.args[1] != 2 {
		t.Fatalf("CSI =5;2u parse mismatch: %+v", csi)
	}

	csi.reset()
	csi.buf = []byte("2 q")
	csi.parse()
	if csi.mode != 'q' || csi.interm != ' ' || len(csi.args) != 1 || csi.args[0] != 2 {
		t.Fatalf("CSI 2 SP q parse mismatch: %+v", csi)
	}
}

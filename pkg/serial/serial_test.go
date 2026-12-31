package serial

import "testing"

func TestConfigNormalizeAndValidation(t *testing.T) {
	cfg, err := (Config{Path: "/dev/cu.usbserial-0001"}).Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaudRate != 115200 || cfg.DataBits != 8 || cfg.StopBits != 1 || cfg.Parity != ParityNone {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	for _, bad := range []Config{
		{Path: ""},
		{Path: "/dev/cu.usb0", BaudRate: 50},
		{Path: "/dev/cu.usb0", DataBits: 9},
		{Path: "/dev/cu.usb0", StopBits: 3},
	} {
		if _, err := bad.Normalize(); err == nil {
			t.Fatalf("expected invalid config %+v to fail", bad)
		}
	}
	if _, err := ListPorts(); err != nil {
		t.Fatalf("ListPorts failed: %v", err)
	}
}

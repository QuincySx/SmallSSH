package desktop

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

func TestPresenceTrayUsesShieldTemplate(t *testing.T) {
	opts, err := trayOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !opts.IconIsTemplate {
		t.Fatal("the system must tint the tray icon")
	}
	icon, err := png.Decode(bytes.NewReader(opts.Icon))
	if err != nil {
		t.Fatal(err)
	}
	if icon.Bounds() != image.Rect(0, 0, 36, 36) {
		t.Fatalf("expected an 18 pt shield at 2x, got %v", icon.Bounds())
	}
	for y := range 36 {
		for x := range 36 {
			r, g, b, _ := icon.At(x, y).RGBA()
			if r|g|b != 0 {
				t.Fatalf("colored tray pixel at (%d, %d)", x, y)
			}
		}
	}
	// Check the transparent surround and both cuts of >_ against solid ink.
	for _, p := range []image.Point{{2, 3}, {11, 14}, {25, 20}} {
		if _, _, _, a := icon.At(p.X, p.Y).RGBA(); a != 0 {
			t.Errorf("expected transparent background or prompt at %v", p)
		}
	}
	for _, p := range []image.Point{{5, 14}, {18, 11}, {24, 24}} {
		if _, _, _, a := icon.At(p.X, p.Y).RGBA(); a != 0xffff {
			t.Errorf("missing shield at %v", p)
		}
	}
}

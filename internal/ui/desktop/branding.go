package desktop

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	workbench "sshclient"
	"sshclient/design/logo"
)

const applicationName = "SmallSSH"

// Decode once, rather than loading an image on each approval frame.
var appIcon, _ = ui.DecodeBitmap(workbench.AppIconPNG)

func trayOptions(menu *mygo.Menu) (mygo.TrayOptions, error) {
	shield, err := ui.ParseSVG(logo.MarkInk)
	if err != nil {
		return mygo.TrayOptions{}, err
	}
	// MyGo displays the status item at 18 pt. Keep only the shield's
	// coverage at 2x so the system can tint it against the menu bar.
	const pixels = 18 * 2
	mask := shield.Image(pixels, pixels, nil)
	icon := image.NewRGBA(mask.Bounds())
	draw.DrawMask(icon, icon.Bounds(), image.Black, image.Point{}, mask, image.Point{}, draw.Src)
	var data bytes.Buffer
	if err := png.Encode(&data, icon); err != nil {
		return mygo.TrayOptions{}, err
	}
	return mygo.TrayOptions{
		ID: "ssh-client-workbench", ToolTip: applicationName, Menu: menu,
		Icon: data.Bytes(), IconIsTemplate: true,
	}, nil
}

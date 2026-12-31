// Package linuxassist provides pure-Go, zero-dependency command templates and
// output parsers for diagnosing Linux X11/VNC blank screens (VT lock switches,
// DPMS monitor sleep) and deploying an isolated loopback-only TigerVNC desktop.
package linuxassist

import (
	"fmt"
	"strings"
)

const xauthPreamble = `XAUTH=""
for f in /var/run/lightdm/root/:0 /run/lightdm/root/:0 "$HOME/.Xauthority" /home/*/.Xauthority; do
  if [ -r "$f" ]; then XAUTH="$f"; break; fi
done
if [ -z "$XAUTH" ]; then
  XAUTH="$(ps axww 2>/dev/null | sed -n 's/.*-auth \([^ ]*\).*/\1/p' | head -n 1)"
fi
[ -n "$XAUTH" ] && export XAUTHORITY="$XAUTH"`

// DiagnoseCommand inspects active systemd-logind graphical sessions, X11 DPMS
// monitor state, and listening VNC ports (5900-5999) without modifying state.
const DiagnoseCommand = xauthPreamble + `
echo "=== SESSIONS ==="
for s in $(loginctl list-sessions --no-legend 2>/dev/null | awk '{print $1}'); do
  loginctl show-session "$s" -p Display -p Active -p Type -p Class 2>/dev/null | tr '\n' ' '; echo
done
echo "=== DPMS ==="
DISPLAY=:0 xset q 2>&1 | grep -E "Monitor is|DPMS is|timeout:" || true
echo "=== LISTEN ==="
ss -tlnp 2>/dev/null | grep -E ":59[0-9]{2}" || true`

// WakeCommand unlocks and activates the :0 graphical session, switches back to
// its VT, and wakes the X11 :0 display from DPMS/blank with the proper XAUTHORITY.
const WakeCommand = xauthPreamble + `
loginctl unlock-sessions 2>/dev/null || true
for s in $(loginctl list-sessions --no-legend 2>/dev/null | awk '{print $1}'); do
  if loginctl show-session "$s" -p Display 2>/dev/null | grep -q "Display=:0"; then
    loginctl activate "$s" 2>/dev/null || true
    loginctl unlock-session "$s" 2>/dev/null || true
  fi
done
chvt 7 2>/dev/null || true
DISPLAY=:0 xset dpms force on 2>/dev/null || true
DISPLAY=:0 xset s reset 2>/dev/null || true
echo "WOKEN_OK"`

// DisableBlankCommand wakes display :0 and disables X11 screen blanking, DPMS,
// XFCE power-manager blanking, and user-level light-locker autostart.
const DisableBlankCommand = xauthPreamble + `
loginctl unlock-sessions 2>/dev/null || true
for s in $(loginctl list-sessions --no-legend 2>/dev/null | awk '{print $1}'); do
  if loginctl show-session "$s" -p Display 2>/dev/null | grep -q "Display=:0"; then
    loginctl activate "$s" 2>/dev/null || true
    loginctl unlock-session "$s" 2>/dev/null || true
  fi
done
chvt 7 2>/dev/null || true
DISPLAY=:0 xset s off -dpms s noblank 2>/dev/null || true
DISPLAY=:0 xset dpms force on 2>/dev/null || true
if command -v xfconf-query >/dev/null 2>&1; then
  DISPLAY=:0 xfconf-query -c xfce4-power-manager -p /xfce4-power-manager/dpms-enabled -n -t bool -s false 2>/dev/null || true
  DISPLAY=:0 xfconf-query -c xfce4-power-manager -p /xfce4-power-manager/blank-on-ac -n -t int -s 0 2>/dev/null || true
  DISPLAY=:0 xfconf-query -c xfce4-power-manager -p /xfce4-power-manager/lock-screen-suspend-hibernate -n -t bool -s false 2>/dev/null || true
fi
mkdir -p "$HOME/.config/autostart"
install -m 644 /dev/stdin "$HOME/.config/autostart/light-locker.desktop" << "EOF"
[Desktop Entry]
Type=Application
Name=Screen Locker
Hidden=true
EOF
pkill -x light-locker 2>/dev/null || true
echo "BLANK_DISABLED_OK"`

// TigerVNCSetupCommand returns a shell script that installs TigerVNC if needed,
// writes a user-level ~/.vnc/xstartup, picks a free X11 display (:2..:9), and
// starts an isolated loopback-only (-localhost yes) Xtigervnc desktop on port.
func TigerVNCSetupCommand(port int) string {
	return fmt.Sprintf(`set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
if ! command -v Xtigervnc >/dev/null 2>&1; then
  if command -v apt-get >/dev/null 2>&1; then
    apt-get update -qq && apt-get install -y -qq tigervnc-standalone-server dbus-x11
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y -q tigervnc-server
  else
    echo "UNSUPPORTED_PKG_MANAGER" >&2
    exit 2
  fi
fi
mkdir -p "$HOME/.vnc"
DESKTOP_CMD=""
if command -v startxfce4 >/dev/null 2>&1; then
  DESKTOP_CMD="exec dbus-launch --exit-with-session startxfce4"
elif command -v mate-session >/dev/null 2>&1; then
  DESKTOP_CMD="exec dbus-launch --exit-with-session mate-session"
elif command -v gnome-session >/dev/null 2>&1; then
  DESKTOP_CMD="exec dbus-launch --exit-with-session gnome-session"
elif command -v startplasma-x11 >/dev/null 2>&1; then
  DESKTOP_CMD="exec dbus-launch --exit-with-session startplasma-x11"
else
  DESKTOP_CMD="exec xterm"
fi
install -m 755 /dev/stdin "$HOME/.vnc/xstartup" << EOF
#!/bin/sh
unset SESSION_MANAGER
unset DBUS_SESSION_BUS_ADDRESS
export XDG_SESSION_TYPE=x11
$DESKTOP_CMD
EOF
DISP=""
for n in 2 3 4 5 6 7 8 9; do
  if [ ! -e "/tmp/.X11-unix/X$n" ]; then
    DISP=":$n"
    break
  fi
done
if [ -z "$DISP" ]; then
  echo "NO_FREE_DISPLAY" >&2
  exit 3
fi
PASS_OPT=""
if [ -f "$HOME/.vnc/passwd" ]; then
  PASS_OPT="-rfbauth $HOME/.vnc/passwd"
else
  PASS_OPT="-SecurityTypes None"
fi
tigervncserver "$DISP" -rfbport %d -localhost yes -geometry 1440x900 -depth 24 $PASS_OPT -xstartup "$HOME/.vnc/xstartup" -AlwaysShared -AcceptSetDesktopSize=1
sleep 1
echo "TIGERVNC_READY port=%d display=$DISP"
ss -tlnp 2>/dev/null | grep ":%d" || true`, port, port, port)
}

// Diagnosis summarizes structured findings parsed from DiagnoseCommand output.
type Diagnosis struct {
	Details     string
	HasVT8Lock  bool
	HasDPMSOff  bool
	HasTigerVNC bool
	TigerPort   string
}

// ParseDiagnosis extracts VT lock-screen switching, DPMS monitor sleep, and
// active TigerVNC listener state from the output of DiagnoseCommand.
func ParseDiagnosis(output string) Diagnosis {
	var d Diagnosis
	d.Details = strings.TrimSpace(output)
	lines := strings.Split(output, "\n")
	d0Inactive := false
	d1Active := false
	for _, line := range lines {
		l := strings.TrimSpace(line)
		if strings.Contains(l, "Display=:0") && strings.Contains(l, "Active=no") {
			d0Inactive = true
		}
		if (strings.Contains(l, "Display=:1") || strings.Contains(l, "Class=greeter")) && strings.Contains(l, "Active=yes") {
			d1Active = true
		}
		if strings.Contains(l, "Monitor is Off") || strings.Contains(l, "Monitor is in Standby") || strings.Contains(l, "Monitor is in Suspend") {
			d.HasDPMSOff = true
		}
		if strings.Contains(l, "Xtigervnc") {
			d.HasTigerVNC = true
			if idx := strings.Index(l, ":59"); idx >= 0 && idx+5 <= len(l) {
				d.TigerPort = l[idx+1 : idx+5]
			}
		}
	}
	d.HasVT8Lock = d0Inactive && d1Active
	return d
}

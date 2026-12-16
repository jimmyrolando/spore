# Manual install (other distros)

Spore's reference platform is NixOS with niri. Tried so far on Arch (Quickshell 0.3.2, Qt 6.12, niri 26.04, and Hyprland 0.56 and 0.57); this is the
path to follow elsewhere. It needs systemd.

```sh
git clone https://github.com/jimmyrolando/spore && cd spore
./install.sh        # for your user only; ./uninstall.sh removes it
```

It copies the shell to `~/.local/share/spore`, the commands (`spore`,
`spore-ipc`, `spore-files`) to `~/.local/bin` and Files to the app launchers.
The five official wallpapers go to `~/Pictures/Wallpapers` if that folder doesn't exist, to fill the grid in Settings, and rofi gets Spore's theme if you have no `~/.config/rofi/config.rasi`. Your settings and state are never touched. Then add `spawn-at-startup "spore"`
and the shortcuts from [`examples/niri.kdl`](../examples/niri.kdl) to niri's
config (the `binds` lines go inside the `binds { }` block you already have: niri allows only one). niri starts `spore` from its own environment, so `~/.local/bin` has to be in your PATH at login (`export PATH="$HOME/.local/bin:$PATH"` in `~/.profile` or `~/.bash_profile`).

## Hyprland

If you use Hyprland instead of niri, add the lines in
[`examples/hyprland.lua`](../examples/hyprland.lua) to `~/.config/hypr/hyprland.lua`
(Hyprland 0.57 and newer, whose config is Lua), or the ones in
[`examples/hyprland.conf`](../examples/hyprland.conf) to `hyprland.conf` (0.56 and
older). The shell
looks the same; the differences are that the bar shows the workspaces that
exist (Hyprland makes one when you go to it), and there's no indicator for
ongoing screen captures.

## What it needs

| What | Used for |
|---|---|
| `quickshell` 0.3.1 or newer, with Qt's `qtmultimedia` and image plugins (`qtimageformats`, `kimageformats`) | the shell; video wallpapers; HEIC/AVIF/JXL |
| `niri` | the compositor |
| `matugen` | the palette from the wallpaper |
| `ffmpeg` (with `ffprobe`) | video wallpapers and thumbnails |
| `glib2` (`gio`), `libarchive` (`bsdtar`), `poppler` (`pdftoppm`) | Files |
| `cliphist`, `wl-clipboard` | the clipboard |
| `bluez-utils` on Arch (`bluetoothctl`) | the Bluetooth page |
| `adw-gtk-theme` (adw-gtk3) | GTK apps in Spore's colors |
| `dconf`, `curl`, `gawk`, `rofi`, `kitty` | themes, weather, the launcher |
| `papirus-icon-theme` | the icons in rofi and GTK apps |
| `ddcutil` | external monitors' brightness |
| `wf-recorder`, `slurp` | recording the screen (slurp chooses the part) |
| `cups` (`lpstat`, `lpadmin`, `ippfind`), `avahi` | the Printers section (finding printers needs Avahi) |
| PipeWire, NetworkManager, BlueZ, UPower, udisks2 | the Control Center's pages |
| Noto Sans, JetBrainsMono Nerd Font | the fonts |
| `go`, only to install (optional) | spored, built by `install.sh`: a browser's "Show in folder" opens Spore Files, and Files' copies, the lock before sleeping and the drives go through it instead of scripts |

On Arch: `quickshell niri matugen ffmpeg glib2 libarchive poppler cliphist
wl-clipboard bluez-utils adw-gtk-theme papirus-icon-theme dconf curl gawk rofi kitty ddcutil wf-recorder slurp swaylock noto-fonts
ttf-jetbrains-mono-nerd qt6-multimedia qt6-imageformats kimageformats go`
Plus the services: `pipewire-pulse wireplumber networkmanager bluez upower
udisks2 mesa` (enable `NetworkManager`, `bluetooth`, `upower` and `udisks2`).
Package names may need adjusting.

## What needs root (once)

- **Lockscreen:** a PAM service named `swaylock` (the `swaylock` package
  creates it).
- **External monitors' brightness:** load `i2c-dev` and add your user to the
  `i2c` group.

The greeter isn't part of the manual install.

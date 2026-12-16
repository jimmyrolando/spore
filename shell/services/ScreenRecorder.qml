import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.Services.Notifications
import "../common/session.js" as Session

// Recording the screen to a video, like macOS's Cmd+Shift+5: a part of it
// chosen with the mouse (slurp) or a whole screen, into "Screen Recordings"
// in the Videos folder. While it records, the bar's red dot shows the time
// (ScreencastIndicator.qml) and a click on it stops; the same shortcut again
// stops too. The end is a notification with Show in Files and Copy.
//
// wf-recorder does the recording (the compositor's screencopy: niri and
// Hyprland have it). It writes limited-range BT.601 but marks it full range,
// so players showed it washed out: when it stops, ffmpeg fixes the marks
// without encoding again (a copy) and moves the index to the front, so it
// plays as soon as it starts loading.
Scope {
    id: root

    property NotificationService notifications: null
    // The palette's accent, for slurp's frame.
    property color accent: "#4c8bf5"

    // "" | "choosing" (slurp) | "recording" | "saving"
    property string phase: ""
    readonly property bool busy: phase !== ""
    readonly property bool recording: phase === "recording"
    // When the recording started (ms), for the bar's time.
    property real startedAt: 0

    readonly property string icon: "media-record"

    // Starts recording `mode` ("region" or "screen", the focused one is
    // `output`), or stops what's under way: the same shortcut does both.
    function toggle(mode: string, output: string): void {
        if (busy) stop()
        else start(mode, output)
    }

    function start(mode: string, output: string): void {
        if (busy) return
        if (mode === "screen" && !output) {
            report("Can't record the screen", "Which screen has the focus isn't known yet.")
            return
        }
        failure = ""
        phase = mode === "region" ? "choosing" : "recording"
        recorder.command = ["sh", "-c", script, "sh", mode,
            mode === "region" ? slurpColor(accent, 1) : output, slurpColor(accent, 0.12)]
        recorder.running = true
    }

    // Choosing: slurp goes away (nothing is recorded). Recording: wf-recorder
    // stops and finishes the file. Only the script's children get it: the
    // script goes on to fix the colors.
    function stop(): void {
        if (!recorder.running || phase === "saving") return
        Quickshell.execDetached(["pkill", "-INT", "-P", String(recorder.processId)])
    }

    // #rrggbbaa, as slurp takes its colors.
    function slurpColor(c: color, alpha: real): string {
        const hex = v => Math.round(v * 255).toString(16).padStart(2, "0")
        return "#" + hex(c.r) + hex(c.g) + hex(c.b) + hex(alpha)
    }

    // Arguments: the mode, then "region": the frame's color, the fill's;
    // "screen": the output. Each step says itself on a line ("recording",
    // "saving", "done <path>", "error <message>"); exit 3 is slurp cancelled.
    readonly property string script: `
        mode=$1
        dirs="\${XDG_CONFIG_HOME:-$HOME/.config}/user-dirs.dirs"
        [ -f "$dirs" ] && . "$dirs"
        dir="\${XDG_VIDEOS_DIR:-$HOME/Videos}/Screen Recordings"
        if [ "$mode" = region ]; then
            where=$(slurp -d -c "$2" -s "$3" -b '#00000040' -w 2) || exit 3
            [ -n "$where" ] || exit 3
            set -- -g "$where"
        else
            set -- -o "$2"
        fi
        mkdir -p -- "$dir" || { echo "error Can't make $dir"; exit 1; }
        name="Screen Recording $(date '+%Y-%m-%d at %H.%M.%S')"
        raw="$dir/.$name.mp4"
        out="$dir/$name.mp4"
        echo recording
        # In the foreground: it gets the SIGINT (stop), not this script.
        wf-recorder "$@" -y -D -r 30 -c libx264 -x yuv420p \
            -p preset=veryfast -p crf=20 -f "$raw" 2> "$raw.log"
        if [ ! -s "$raw" ]; then
            echo "error $(grep -v '^$' "$raw.log" | tail -n 1)"
            rm -f -- "$raw" "$raw.log"
            exit 1
        fi
        echo saving
        if ffmpeg -v error -y -i "$raw" -c copy -movflags +faststart \
            -bsf:v "h264_metadata=video_full_range_flag=0:colour_primaries=1:transfer_characteristics=1:matrix_coefficients=6" \
            "$out" 2> "$raw.log"; then
            rm -f -- "$raw" "$raw.log"
        else
            # Kept as it came: it plays, only its colors look washed out.
            mv -f -- "$raw" "$out"
            rm -f -- "$raw.log"
        fi
        echo "done $out"`

    property string failure: ""

    Process {
        id: recorder
        stdout: SplitParser {
            onRead: line => {
                if (line === "recording") {
                    root.startedAt = Date.now()
                    root.phase = "recording"
                } else if (line === "saving") {
                    root.phase = "saving"
                } else if (line.startsWith("done ")) {
                    root.saved(line.slice(5))
                } else if (line.startsWith("error ")) {
                    root.failure = line.slice(6)
                }
            }
        }
        onExited: (code, status) => {
            const was = root.phase
            root.phase = ""
            // 3: slurp was cancelled (Escape, or the shortcut again).
            if (code !== 0 && code !== 3)
                root.report("The screen wasn't recorded", root.failure || (was === "choosing" ? "slurp didn't start" : "wf-recorder stopped"))
        }
    }

    function saved(path: string): void {
        if (!notifications) return
        const name = path.slice(path.lastIndexOf("/") + 1)
        notifications.postWithActions("Screen Recording", icon, "Screen recording saved", name,
            NotificationUrgency.Normal,
            [{ identifier: "show", text: "Show in Files" }, { identifier: "copy", text: "Copy" }],
            action => {
                if (action === "copy") copy(path)
                else show(path)
            }, false)
    }

    function report(summary: string, body: string): void {
        console.warn("ScreenRecorder:", summary, body)
        if (notifications) notifications.post("Screen Recording", icon, summary, body, NotificationUrgency.Normal)
    }

    function uri(path: string): string {
        return "file://" + path.split("/").map(encodeURIComponent).join("/")
    }

    // Files with the video selected (spored's FileManager1).
    function show(path: string): void {
        Quickshell.execDetached(Session.command(["gdbus", "call", "--session", "--dest", "org.freedesktop.FileManager1",
            "--object-path", "/org/freedesktop/FileManager1", "--method", "org.freedesktop.FileManager1.ShowItems",
            "['" + uri(path).replace(/'/g, "%27") + "']", ""]))
    }

    // The file, as Files copies one: a chat or another file manager pastes it.
    function copy(path: string): void {
        Quickshell.execDetached(["sh", "-c", "printf '%s\\r\\n' \"$1\" | wl-copy --type text/uri-list", "sh", uri(path)])
    }
}

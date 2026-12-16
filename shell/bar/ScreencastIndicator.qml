import QtQuick
import Quickshell
import Quickshell.Services.Pipewire
import "../common"
import "../services"

// Screen sharing ("screencast" widget), like macOS's dot: it shows only
// while an app records or shares the screen (OBS, a call in the browser…).
// Just the dot, on the bar: no capsule (Bar.bareWidgets), no background and
// no click; on hover, the tooltip says which app and which screen or window.
// While Spore itself records (ScreenRecorder.qml) the dot has the time next
// to it, and a click stops.
//
// The compositor reports the captures (Compositor.casts). The app isn't in
// that report: PipeWire is searched for the node the capture's stream goes
// to. Spore's own recording isn't one of them (it's a screencopy, not a
// PipeWire stream): it's the recorder that says so.
Item {
    id: root

    required property Theme theme
    property Compositor compositor: null
    property ScreenRecorder recorder: null

    readonly property var casts: compositor ? compositor.casts.filter(c => c.active) : []
    readonly property bool recording: recorder !== null && recorder.recording
    readonly property bool shown: casts.length > 0 || recording

    // "0:42", "1:05:09": how long Spore has been recording.
    property real now: Date.now()
    Timer {
        running: root.recording
        interval: 1000
        repeat: true
        triggeredOnStart: true
        onTriggered: root.now = Date.now()
    }
    readonly property string elapsed: {
        const s = Math.max(0, Math.floor((now - (recorder ? recorder.startedAt : now)) / 1000))
        const two = n => String(n).padStart(2, "0")
        const h = Math.floor(s / 3600), m = Math.floor(s / 60) % 60
        return h > 0 ? h + ":" + two(m) + ":" + two(s % 60) : m + ":" + two(s % 60)
    }

    // The app receiving the capture: the target of the link leaving the
    // compositor's node. On NixOS wrapped programs are called ".obs-wrapped":
    // the name is cleaned up and its .desktop is looked up, first by the
    // command it runs (OBS's runs "obs" but its id is com.obsproject.Studio)
    // and otherwise by name.
    function appName(cast: var): string {
        const link = Pipewire.linkGroups.values.find(l => l.source && l.target && l.source.id === cast.pwNodeId)
        if (!link) return ""
        const raw = link.target.name.replace(/^\./, "").replace(/-wrapped$/, "")
        const entry = DesktopEntries.applications.values.find(d => d.command && d.command.length > 0
                && d.command[0].split("/").pop() === raw)
            ?? DesktopEntries.heuristicLookup(raw)
        return entry && entry.name ? entry.name : raw
    }

    // A fixed red and not the palette's (theme.danger): in dark palettes that
    // one is deliberately light (for text), and a recording indicator must
    // always look equally strong, like on macOS. Apple's system red.
    readonly property color dotColor: "#ff3b30"

    // Just enough for the dot (and the time), plus a little room to hit it
    // with the mouse.
    implicitWidth: content.implicitWidth + 6
    implicitHeight: 24

    Row {
        id: content
        anchors.centerIn: parent
        height: parent.height
        spacing: 5

        Rectangle {
            anchors.verticalCenter: parent.verticalCenter
            width: 8
            height: 8
            radius: 4
            color: root.dotColor
        }

        BarText {
            visible: root.recording
            theme: root.theme
            text: root.elapsed
            font.features: { "tnum": 1 }
        }
    }

    HoverHandler {
        id: hover
        cursorShape: root.recording ? Qt.PointingHandCursor : Qt.ArrowCursor
    }

    TapHandler {
        enabled: root.recording
        onTapped: root.recorder.stop()
    }

    BarTooltip {
        theme: root.theme
        hovered: hover.hovered
        rows: (root.recording ? [{ label: "Recording", value: "Click to stop" }] : []).concat(root.casts.map(c => ({
            label: root.appName(c) || "Screen",
            value: c.output ? "Sharing " + c.output : "Sharing a window"
        })))
    }
}

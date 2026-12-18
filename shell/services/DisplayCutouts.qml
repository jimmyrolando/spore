import QtQuick
import Quickshell
import Quickshell.Io

// The camera housing (notch) of a screen, when one covers the top of it. A VM
// that fills a MacBook's whole panel (vzdesk's full screen beside the camera)
// says where the housing is in /run/vzdesk/display-cutouts.json, Omarchy's
// schema plus `left` and `right`:
//   { "panels": [ { "connector": "Virtual-1", "width": 2936, "height": 1912,
//                   "top": 64, "left": 1255, "right": 1681 } ] }
// In the mode's pixels: `top` rows covered, and the columns from `left` up to
// `right`. A panel applies while the connector's mode is within 4 px of its
// size (Omarchy's tolerance): a window or another display never matches.
// Without `left` and `right`, a centered housing 14.5% of the width wide.
Scope {
    id: root

    property string path: "/run/vzdesk/display-cutouts.json"
    property var panels: []

    // The housing on a screen in logical pixels from the screen's left edge
    // ({ top, left, right }), or null.
    function forScreen(screen: var): var {
        if (!screen || screen.width <= 0) return null
        const scale = screen.devicePixelRatio > 0 ? screen.devicePixelRatio : 1
        const width = Math.round(screen.width * scale)
        const height = Math.round(screen.height * scale)
        const panel = panels.find(p => p.connector === screen.name
            && Math.abs(p.width - width) <= 4 && Math.abs(p.height - height) <= 4)
        if (!panel || !(panel.top > 0)) return null
        const sides = panel.left >= 0 && panel.right > panel.left
        const left = sides ? panel.left : panel.width * (1 - 0.145) / 2
        const right = sides ? panel.right : panel.width * (1 + 0.145) / 2
        return { top: Math.ceil(panel.top / scale), left: Math.floor(left / scale), right: Math.ceil(right / scale) }
    }

    FileView {
        path: root.path
        printErrors: false
        watchChanges: true
        onFileChanged: reload()
        onLoaded: {
            try {
                const panels = JSON.parse(text()).panels
                root.panels = Array.isArray(panels) ? panels : []
            } catch (e) {
                // Half written: the next change brings it whole.
            }
        }
        onLoadFailed: root.panels = []
    }
}

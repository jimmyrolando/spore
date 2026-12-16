import QtQuick
import QtQml.Models
import Qt.labs.folderlistmodel
import "fileutil.js" as Util

// The open folder's entries, ready for the views. FolderListModel reads the
// folder and follows it (a file that appears or disappears shows up by
// itself) and a SortFilterProxyModel sorts it: folders first, "img2" before
// "img10". While filtering, the views show `matches` instead: the entries
// whose name contains the text, in the same order, remade when the text or
// the folder changes. (Not a FunctionFilter in the proxy: in Qt 6.11,
// destroying one crashed the process every time it ended or reloaded.)
//
// `model` is what the views show; entry() and rowOf() read it, whichever it
// is.
//
// The Recent place (`folder` is Util.recentPath) isn't a folder: its
// entries come from Recents.qml, newest first and not sorted again, each
// with a name of its own (pathOf() says where it is). Nor is the Trash
// place with spored: every Trash in one list (fillTrash).
QtObject {
    id: root

    property string folder: ""
    property bool showHidden: false
    // Part of the name, case-insensitive ("" = everything).
    property string filterText: ""
    // "name" | "size" | "modified" | "kind" (in the merged Trash, "modified"
    // is when it was deleted: see fillTrash)
    property string sortBy: "name"
    property bool descending: false

    // The Recent place's list (files.qml has the one for all windows).
    property Recents recents: null
    readonly property bool recent: folder === Util.recentPath

    // The Trash place with spored: every Trash (the home one and each disk's,
    // FileOps.trashes) in one list, sorted here like a folder. Each entry
    // keeps its name; one already taken by another Trash's gets the disk's
    // name after it, "photo.jpg (T5)" (pathOf() says where it really is).
    property FileOps trashFeed: null
    readonly property bool trashMerged: trashFeed !== null && trashFeed.trashListed && folder === trashFeed.trashFiles

    // Recent or the merged Trash: not a folder, a list of their own.
    readonly property bool listedPlace: recent || trashMerged
    readonly property ListModel placeList: recent ? recentList : trashList

    readonly property var model: filterText ? matches : listedPlace ? placeList : proxy
    // Entries shown (filtered) and in the folder.
    property int count: 0
    readonly property int totalCount: listedPlace ? placeList.count : source.count
    readonly property bool ready: recent ? recents !== null && recents.loaded : trashMerged ? true : source.status === FolderListModel.Ready
    // The names in the folder (name -> true), shown or not: the window keeps
    // its selection to the ones still there.
    property var present: ({})
    // Goes up with any change to the entries, also one that keeps the count
    // (a rename, a new size): what's read with entry() follows it.
    property int revision: 0

    onFilterTextChanged: refilter()
    onModelChanged: countShown()

    // Before `source` on purpose: QML sets bindings in the order they're
    // written, and the proxy has to be given the folder model before its
    // folder is set. FolderListModel (Qt 6.11) starts a reset then and ends
    // it once the listing comes (or the next folder is set); a proxy given it
    // in between got only the end, and Qt warned "endResetModel called on
    // QQmlSortFilterProxyModel without calling beginResetModel first" every
    // time Files started (tools/test.sh looks for it in the log).
    property SortFilterProxyModel proxy: SortFilterProxyModel {
        model: root.source
        // In order of priority: folders first, then the chosen column, and the
        // name to break ties.
        sorters: [
            RoleSorter {
                roleName: "fileIsDir"
                sortOrder: Qt.DescendingOrder
            },
            RoleSorter {
                roleName: "fileSize"
                enabled: root.sortBy === "size"
                sortOrder: root.descending ? Qt.DescendingOrder : Qt.AscendingOrder
            },
            RoleSorter {
                roleName: "fileModified"
                enabled: root.sortBy === "modified"
                sortOrder: root.descending ? Qt.DescendingOrder : Qt.AscendingOrder
            },
            StringSorter {
                roleName: "fileSuffix"
                enabled: root.sortBy === "kind"
                caseSensitivity: Qt.CaseInsensitive
                sortOrder: root.descending ? Qt.DescendingOrder : Qt.AscendingOrder
            },
            StringSorter {
                roleName: "fileName"
                numericMode: true
                caseSensitivity: Qt.CaseInsensitive
                sortOrder: root.sortBy === "name" && root.descending ? Qt.DescendingOrder : Qt.AscendingOrder
            }
        ]
    }

    property FolderListModel source: FolderListModel {
        // The window gives `folder` only once it's complete, as folderUri
        // needs. Until then "/", a few entries that are always there: with
        // none, the model lists the process's working folder, which can be a
        // huge one (spore-files run from a terminal there).
        folder: root.folder && !root.listedPlace ? Util.folderUri(root.folder) : "file:///"
        showDirsFirst: false
        showDotAndDotDot: false
        showHidden: root.showHidden
        // The proxy sorts.
        sortField: FolderListModel.Unsorted
    }

    property ListModel matches: ListModel {}

    property ListModel recentList: ListModel {}

    onRecentChanged: {
        if (recent && recents) {
            recents.active = true
            // What was there last time may have gone since.
            if (recents.loaded) recents.check()
        }
        fillRecent()
    }

    property Connections recentFeed: Connections {
        target: root.recents
        function onItemsChanged() { root.fillRecent() }
    }

    function fillRecent(): void {
        recentList.clear()
        if (recent && recents) {
            recentList.append(recents.items.map(i => ({
                fileName: i.name, filePath: i.path, fileIsDir: i.isDir, fileSize: i.size, fileModified: i.modified
            })))
        }
        changed()
    }

    property ListModel trashList: ListModel {}
    // Name shown -> { path, origin, deleted, disk }.
    property var trashByName: ({})

    onTrashMergedChanged: fillTrash()
    onSortByChanged: if (trashMerged) fillTrash()
    onDescendingChanged: if (trashMerged) fillTrash()

    property Connections trashFeedConnection: Connections {
        target: root.trashFeed
        function onTrashesChanged() { if (root.trashMerged) root.fillTrash() }
    }

    function fillTrash(): void {
        const items = []
        const byName = {}
        if (trashMerged) {
            for (const t of trashFeed.trashes) {
                for (const e of t.entries) {
                    let name = e.name
                    if (byName[name]) {
                        const base = name + " (" + t.disk + ")"
                        name = base
                        for (let k = 2; byName[name]; k++) name = base + " " + k
                    }
                    byName[name] = { path: e.path, origin: e.origin, deleted: e.deleted, disk: t.disk }
                    items.push({ fileName: name, filePath: e.path, fileIsDir: e.isDir, fileSize: e.size,
                        fileModified: new Date(e.modified), suffix: Util.extension(e.name),
                        deleted: root.deletionTime(e.deleted) })
                }
            }
        }
        // As the proxy sorts a folder: folders first, then the column, then
        // the name ("img2" before "img10").
        const sign = descending ? -1 : 1
        items.sort((a, b) => {
            // By when it was deleted, folders and files mix: what was deleted
            // last is at the top (or the bottom), whatever it is.
            if (sortBy !== "modified" && a.fileIsDir !== b.fileIsDir) return a.fileIsDir ? -1 : 1
            let order = 0
            if (sortBy === "size") order = a.fileSize - b.fileSize
            else if (sortBy === "modified") order = a.deleted - b.deleted
            else if (sortBy === "kind") order = Util.naturalCompare(a.suffix, b.suffix)
            if (order !== 0) return sign * order
            return (sortBy === "name" ? sign : 1) * Util.naturalCompare(a.fileName, b.fileName)
        })
        trashByName = byName
        syncTrashList(items.map(i => ({
            fileName: i.fileName, filePath: i.filePath, fileIsDir: i.fileIsDir, fileSize: i.fileSize, fileModified: i.fileModified
        })))
        changed()
    }

    // Makes trashList the rows given touching only what changed, as
    // FolderListModel does for a folder: emptying and refilling it remade
    // every row, and every picture in the Trash was decoded again each time
    // something was deleted or restored. Rows are known by their path.
    function syncTrashList(rows: var): void {
        const wanted = {}
        for (const r of rows) wanted[r.filePath] = true
        const placed = {}
        let i = 0
        for (const r of rows) {
            // Ahead of here: what's gone, or a row already placed earlier
            // (the order changed), goes.
            while (i < trashList.count) {
                const path = trashList.get(i).filePath
                if (wanted[path] && !placed[path]) break
                trashList.remove(i)
            }
            const e = i < trashList.count ? trashList.get(i) : null
            if (e && e.filePath === r.filePath) {
                if (e.fileName !== r.fileName || e.fileSize !== r.fileSize || e.fileIsDir !== r.fileIsDir
                        || +e.fileModified !== +r.fileModified)
                    trashList.set(i, r)
            } else {
                trashList.insert(i, r)
            }
            placed[r.filePath] = true
            i++
        }
        if (trashList.count > i) trashList.remove(i, trashList.count - i)
    }

    // A .trashinfo's DeletionDate ("2026-12-16T16:12:05", local time) in ms;
    // 0 if it has none (it sorts as the oldest).
    function deletionTime(text: string): real {
        const time = text ? new Date(text).getTime() : NaN
        return isNaN(time) ? 0 : time
    }

    // When the merged Trash's entry called `name` was deleted, for the list's
    // date column ("" if its .trashinfo doesn't say).
    function deletedText(name: string, timeFormat: string): string {
        const time = trashByName[name] ? deletionTime(trashByName[name].deleted) : 0
        return time ? Util.shortDate(new Date(time), timeFormat) : ""
    }

    // Where the entry called `name` is.
    function pathOf(name: string): string {
        if (recent) return recents ? recents.pathByName[name] || "" : ""
        if (trashMerged) return trashByName[name] ? trashByName[name].path : ""
        return folder === "/" ? "/" + name : folder + "/" + name
    }

    // Every entry, shown or not: [{ path, isDir }] (the thumbnails).
    function all(): var {
        const out = []
        if (listedPlace) {
            for (let i = 0; i < placeList.count; i++) {
                const e = placeList.get(i)
                out.push({ path: e.filePath, isDir: e.fileIsDir })
            }
        } else {
            for (let i = 0; i < source.count; i++) out.push({ path: source.get(i, "filePath"), isDir: source.get(i, "fileIsDir") })
        }
        return out
    }

    // The folder changes under a filter (a file appears, the order changes):
    // the matches are remade once it settles.
    property Timer refilterSoon: Timer {
        interval: 150
        onTriggered: root.refilter()
    }

    property Connections listing: Connections {
        target: root.proxy
        function onRowsInserted() { root.changed() }
        function onRowsRemoved() { root.changed() }
        function onLayoutChanged() { root.changed() }
        function onModelReset() { root.changed() }
        function onDataChanged() { root.revision++ }
    }
    // The proxy doesn't say when the last entries go (thousands deleted at
    // once): the count stayed, with ghosts of them selected.
    property Connections emptied: Connections {
        target: root.source
        function onCountChanged() { if (root.source.count === 0) root.changed() }
    }

    function changed(): void {
        if (filterText) refilterSoon.restart()
        else countShown()
        const names = {}
        if (listedPlace) {
            for (let i = 0; i < placeList.count; i++) names[placeList.get(i).fileName] = true
        } else {
            for (let i = 0; i < source.count; i++) names[source.get(i, "fileName")] = true
        }
        present = names
        revision++
    }

    // The proxy only sorts, so it has as many rows as the source: asking it
    // (rowCount) crashed Quickshell on Qt 6.12.0 (create_mapping).
    function countShown(): void {
        count = filterText ? matches.count : listedPlace ? placeList.count : source.count
    }

    function refilter(): void {
        refilterSoon.stop()
        const found = []
        if (filterText && listedPlace) {
            const needle = filterText.toLowerCase()
            for (let i = 0; i < placeList.count; i++) {
                const e = placeList.get(i)
                if (e.fileName.toLowerCase().includes(needle))
                    found.push({ fileName: e.fileName, filePath: e.filePath, fileIsDir: e.fileIsDir, fileSize: e.fileSize, fileModified: e.fileModified })
            }
        } else if (filterText) {
            const needle = filterText.toLowerCase()
            for (let row = 0; row < source.count; row++) {
                const i = proxy.mapToSource(proxy.index(row, 0)).row
                const name = source.get(i, "fileName")
                if (!name.toLowerCase().includes(needle)) continue
                found.push({
                    fileName: name,
                    filePath: source.get(i, "filePath"),
                    fileIsDir: source.get(i, "fileIsDir"),
                    fileSize: source.get(i, "fileSize"),
                    fileModified: source.get(i, "fileModified")
                })
            }
        }
        matches.clear()
        if (found.length) matches.append(found)
        countShown()
    }

    // The entry in row `row` of `model`, or null.
    function entry(row: int): var {
        if (row < 0 || row >= count) return null
        if (filterText) {
            const match = matches.get(row)
            return {
                name: match.fileName,
                path: match.filePath,
                isDir: match.fileIsDir,
                size: match.fileSize,
                modified: match.fileModified
            }
        }
        if (listedPlace) {
            const e = placeList.get(row)
            return { name: e.fileName, path: e.filePath, isDir: e.fileIsDir, size: e.fileSize, modified: e.fileModified }
        }
        const i = proxy.mapToSource(proxy.index(row, 0)).row
        // The proxy still catching up with a change.
        if (i < 0) return null
        return {
            name: source.get(i, "fileName"),
            path: source.get(i, "filePath"),
            isDir: source.get(i, "fileIsDir"),
            size: source.get(i, "fileSize"),
            modified: source.get(i, "fileModified")
        }
    }

    // What the files among `names` (name -> true) weigh together (folders
    // don't count: their size would take reading them).
    function sizeOf(names: var): real {
        let bytes = 0
        if (listedPlace) {
            for (let i = 0; i < placeList.count; i++) {
                const e = placeList.get(i)
                if (names[e.fileName] && !e.fileIsDir) bytes += e.fileSize
            }
            return bytes
        }
        for (let i = 0; i < source.count; i++) {
            if (names[source.get(i, "fileName")] && !source.get(i, "fileIsDir")) bytes += source.get(i, "fileSize")
        }
        return bytes
    }

    // The row of the entry called `name` in `model`, or -1 (not there, or
    // filtered out).
    function rowOf(name: string): int {
        if (filterText) {
            for (let row = 0; row < matches.count; row++) {
                if (matches.get(row).fileName === name) return row
            }
            return -1
        }
        if (listedPlace) {
            for (let i = 0; i < placeList.count; i++) {
                if (placeList.get(i).fileName === name) return i
            }
            return -1
        }
        for (let i = 0; i < source.count; i++) {
            if (source.get(i, "fileName") === name)
                return proxy.mapFromSource(source.index(i, 0)).row
        }
        return -1
    }

    // The first row of those called `names`, or -1: one pass over the folder
    // (rowOf for each name took seconds with thousands selected).
    function firstRowOf(names: var): int {
        const wanted = new Set(names)
        if (filterText) {
            for (let row = 0; row < matches.count; row++)
                if (wanted.has(matches.get(row).fileName)) return row
            return -1
        }
        if (listedPlace) {
            for (let i = 0; i < placeList.count; i++)
                if (wanted.has(placeList.get(i).fileName)) return i
            return -1
        }
        // The source isn't in the order shown: the lowest row of them all.
        let first = -1
        for (let i = 0; i < source.count; i++) {
            if (!wanted.has(source.get(i, "fileName"))) continue
            const row = proxy.mapFromSource(source.index(i, 0)).row
            if (row >= 0 && (first < 0 || row < first)) first = row
        }
        return first
    }
}

package main

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// The Trash, every one of them, as the freedesktop spec has it
// (https://specifications.freedesktop.org/trash-spec/latest/): the home one,
// $XDG_DATA_HOME/Trash, and on each other disk the one gio trash made at
// its top, $top/.Trash/$uid (a shared .Trash, sticky) or $top/.Trash-$uid.
// Each has files/ with what was deleted and info/ with a NAME.trashinfo
// saying where it came from (Path=, percent-encoded; relative to $top in a
// disk's Trash) and when (DeletionDate=).
//
// Sending to the Trash stays with gio trash. Here: the list for Files'
// Trash place, restoring, deleting for good and emptying, on all of them.

type trashDir struct {
	Dir   string `json:"dir"`
	Files string `json:"files"`
	// The disk's name ("" for the home one): its mount point's last part.
	Disk string `json:"disk"`
	// Where relative Paths start ("" for the home one).
	top string
}

type trashEntry struct {
	// Its name in files/, and where it is.
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
	// Milliseconds since 1970, like Qt's dates.
	Modified int64 `json:"modified"`
	// Where it came from (decoded) and when ("" if it has no record).
	Origin  string `json:"origin"`
	Deleted string `json:"deleted"`
}

type trashList struct {
	trashDir
	Entries []trashEntry `json:"entries"`
}

// Where the mounts are read. tools/test.sh gives its own (SPORE_MOUNTINFO),
// with a disk in its folder: emptying the test's Trash must never reach a
// real disk's.
var mountinfoPath = func() string {
	if p := os.Getenv("SPORE_MOUNTINFO"); p != "" {
		return p
	}
	return "/proc/self/mountinfo"
}()

func homeTrash() string {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(os.Getenv("HOME"), ".local/share")
	}
	return filepath.Join(data, "Trash")
}

// Filesystems a Trash can be on: local ones. Not network ones (a stat on a
// server that's gone hangs) nor the system's own.
var trashFilesystems = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true,
	"f2fs": true, "bcachefs": true, "jfs": true, "nilfs2": true, "reiserfs": true,
	"vfat": true, "exfat": true, "ntfs": true, "ntfs3": true, "fuseblk": true,
	"hfsplus": true, "udf": true, "zfs": true,
}

// The disks' tops, from mountinfo: each mounted filesystem once, whole (not
// a bind mount of a folder inside it, like /nix/store).
func mountTops(mountinfo string) []string {
	var tops []string
	seen := map[string]bool{}
	for _, line := range strings.Split(mountinfo, "\n") {
		fields := strings.Fields(line)
		dash := -1
		for i, f := range fields {
			if f == "-" {
				dash = i
				break
			}
		}
		if dash < 6 || dash+1 >= len(fields) {
			continue
		}
		device, root, top, fstype := fields[2], fields[3], unescapeMount(fields[4]), fields[dash+1]
		if root != "/" || !trashFilesystems[fstype] || seen[device] {
			continue
		}
		seen[device] = true
		tops = append(tops, top)
	}
	return tops
}

// mountinfo writes a space as \040, a tab as \011, a newline as \012 and a
// backslash as \134.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// A folder that's really there and the user's: never through a link.
func ownDir(path string, uid int) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}

// A disk's Trash's files/ and info/, if they're there: real folders and the
// user's too. A disk made on another machine could have files/ as a link to
// the home folder, and emptying the Trash would delete what's in it.
func ownParts(dir string, uid int) bool {
	for _, sub := range []string{"files", "info"} {
		path := filepath.Join(dir, sub)
		if _, err := os.Lstat(path); err == nil && !ownDir(path, uid) {
			return false
		}
	}
	return true
}

// Every Trash there is now: the home one first, then each disk's that
// exists (none is made here: gio trash makes them).
func findTrashes() []trashDir {
	uid := os.Getuid()
	home := homeTrash()
	out := []trashDir{{Dir: home, Files: filepath.Join(home, "files")}}
	seen := map[string]bool{home: true}
	mountinfo, err := os.ReadFile(mountinfoPath)
	if err != nil {
		return out
	}
	for _, top := range mountTops(string(mountinfo)) {
		var candidates []string
		// A shared .Trash: only if it's a real folder with the sticky bit.
		shared := filepath.Join(top, ".Trash")
		if info, err := os.Lstat(shared); err == nil && info.IsDir() && info.Mode()&os.ModeSticky != 0 {
			candidates = append(candidates, filepath.Join(shared, strconv.Itoa(uid)))
		}
		candidates = append(candidates, filepath.Join(top, ".Trash-"+strconv.Itoa(uid)))
		for _, dir := range candidates {
			if seen[dir] || !ownDir(dir, uid) || !ownParts(dir, uid) {
				continue
			}
			seen[dir] = true
			disk := filepath.Base(top)
			if top == "/" {
				disk = "/"
			}
			out = append(out, trashDir{Dir: dir, Files: filepath.Join(dir, "files"), Disk: disk, top: top})
		}
	}
	return out
}

// What a .trashinfo says: where it came from (absolute) and when.
func readTrashInfo(path, top string) (origin, deleted string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if v, ok := strings.CutPrefix(line, "Path="); ok && origin == "" {
			decoded, err := url.PathUnescape(v)
			if err != nil {
				decoded = v
			}
			if !filepath.IsAbs(decoded) {
				if top == "" {
					continue
				}
				decoded = filepath.Join(top, decoded)
			}
			origin = filepath.Clean(decoded)
		} else if v, ok := strings.CutPrefix(line, "DeletionDate="); ok && deleted == "" {
			deleted = v
		}
	}
	return origin, deleted
}

// What's in each Trash: everything in its files/ (with or without a record).
func listTrashes(ctx context.Context) []trashList {
	var out []trashList
	for _, t := range findTrashes() {
		list := trashList{trashDir: t, Entries: []trashEntry{}}
		dirents, _ := os.ReadDir(t.Files)
		for _, d := range dirents {
			if ctx.Err() != nil {
				return out
			}
			path := filepath.Join(t.Files, d.Name())
			info, err := os.Lstat(path)
			if err != nil {
				continue
			}
			origin, deleted := readTrashInfo(filepath.Join(t.Dir, "info", d.Name()+".trashinfo"), t.top)
			list.Entries = append(list.Entries, trashEntry{
				Name: d.Name(), Path: path, IsDir: info.IsDir(), Size: info.Size(),
				Modified: info.ModTime().UnixMilli(), Origin: origin, Deleted: deleted,
			})
		}
		out = append(out, list)
	}
	return out
}

// Changes when anything is added to or taken from a Trash, or one comes or
// goes (a disk plugged in): a folder's time changes with its entries.
func trashSignature() string {
	var b strings.Builder
	for _, t := range findTrashes() {
		b.WriteString(t.Dir)
		for _, sub := range []string{"files", "info"} {
			if info, err := os.Lstat(filepath.Join(t.Dir, sub)); err == nil {
				b.WriteString(" " + strconv.FormatInt(info.ModTime().UnixNano(), 36))
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// The Trash `path` is at the top of (its files/), and its name there: only
// those can be restored or deleted from here. Checked against the Trashes
// there are now, so nothing outside one is ever deleted.
func trashOf(path string) (trashDir, string, bool) {
	path = filepath.Clean(path)
	name := filepath.Base(path)
	if !filepath.IsAbs(path) || name == "." || name == ".." || name == "/" {
		return trashDir{}, "", false
	}
	for _, t := range findTrashes() {
		if filepath.Dir(path) == t.Files {
			return t, name, true
		}
	}
	return trashDir{}, "", false
}

// Back where they came from. The folder is made again if it's gone, and a
// name taken there gets a number. Another disk (a home Trash holding
// something from elsewhere): copied and then deleted. names: where each
// went.
func restore(ctx context.Context, paths []string, p *progress) result {
	var placed []string
	stop := func(r result) result {
		r.names = placed
		return r
	}
	for _, path := range paths {
		if ctx.Err() != nil {
			return stop(result{canceled: true})
		}
		t, name, ok := trashOf(path)
		if !ok {
			return stop(result{err: quoted(path) + " isn't in the Trash"})
		}
		info := filepath.Join(t.Dir, "info", name+".trashinfo")
		origin, _ := readTrashInfo(info, t.top)
		if origin == "" {
			return stop(result{err: "There's no record of where " + quoted(path) + " came from"})
		}
		stat, err := os.Lstat(path)
		if err != nil {
			return stop(failure("Couldn't restore "+quoted(path), err))
		}
		folder := filepath.Dir(origin)
		if err := os.MkdirAll(folder, 0o777); err != nil {
			return stop(failure("Couldn't make "+quoted(folder)+" again", err))
		}
		target := origin
		if exists(target) {
			target = freeName(target, stat.IsDir())
		}
		err = renameNoReplace(path, target)
		if errors.Is(err, syscall.EXDEV) {
			if r := copyInto(ctx, path, target, p); r.err != "" || r.canceled {
				return stop(r)
			}
			err = removeAll(path)
		}
		if err != nil {
			return stop(failure("Couldn't restore "+quoted(path), err))
		}
		_ = os.Remove(info)
		placed = append(placed, target)
		p.add(0, 1, name)
	}
	return stop(result{})
}

// Gone for good, with their records.
func purge(ctx context.Context, paths []string) result {
	var gone []string
	for _, path := range paths {
		if ctx.Err() != nil {
			return result{names: gone, canceled: true}
		}
		t, name, ok := trashOf(path)
		if !ok {
			return result{names: gone, err: quoted(path) + " isn't in the Trash"}
		}
		if err := removeAll(path); err != nil {
			r := failure("Couldn't delete "+quoted(path), err)
			r.names = gone
			return r
		}
		_ = os.Remove(filepath.Join(t.Dir, "info", name+".trashinfo"))
		gone = append(gone, path)
	}
	return result{names: gone}
}

// Every Trash, emptied: what's in files/ and info/ (the folders stay), and
// the size cache. names: the Trashes emptied.
func emptyTrashes(ctx context.Context) result {
	var emptied []string
	for _, t := range findTrashes() {
		for _, sub := range []string{"files", "info"} {
			dir := filepath.Join(t.Dir, sub)
			entries, err := os.ReadDir(dir)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return result{names: emptied, err: "Couldn't empty the Trash" + diskSuffix(t) + ": " + reasonOf(err), reason: reasonOf(err)}
			}
			for _, e := range entries {
				if ctx.Err() != nil {
					return result{names: emptied, canceled: true}
				}
				if err := removeAll(filepath.Join(dir, e.Name())); err != nil {
					r := failure("Couldn't empty the Trash"+diskSuffix(t), err)
					r.names = emptied
					return r
				}
			}
		}
		_ = os.Remove(filepath.Join(t.Dir, "directorysizes"))
		emptied = append(emptied, t.Dir)
	}
	return result{names: emptied}
}

func diskSuffix(t trashDir) string {
	if t.Disk == "" {
		return ""
	}
	return " on “" + t.Disk + "”"
}

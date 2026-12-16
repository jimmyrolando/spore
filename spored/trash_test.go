package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestMountTops(t *testing.T) {
	info := strings.Join([]string{
		`22 1 259:2 / / rw,relatime shared:1 - ext4 /dev/nvme0n1p2 rw`,
		`23 22 259:2 /nix/store /nix/store ro,relatime shared:2 - ext4 /dev/nvme0n1p2 rw`,
		`24 22 0:21 / /proc rw - proc proc rw`,
		`25 22 8:17 / /run/media/me/My\040Disk rw - exfat /dev/sdb1 rw`,
		`26 22 8:17 / /mnt/again rw - exfat /dev/sdb1 rw`,
		`27 22 0:50 / /mnt/server rw - nfs4 server:/x rw`,
	}, "\n")
	got := mountTops(info)
	want := []string{"/", "/run/media/me/My Disk"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("tops %q, want %q", got, want)
	}
}

// A home, a disk with .Trash-$uid and one with a shared, sticky .Trash.
type trashFixture struct {
	home, disk, shared                string
	homeTrash, diskTrash, sharedTrash trashDir
}

func newTrashFixture(t *testing.T) trashFixture {
	t.Helper()
	root := t.TempDir()
	uid := strconv.Itoa(os.Getuid())
	f := trashFixture{
		home:   filepath.Join(root, "home"),
		disk:   filepath.Join(root, "media", "T5"),
		shared: filepath.Join(root, "media", "Old"),
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(f.home, ".local/share"))
	mk := func(dir string) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.homeTrash = trashDir{Dir: filepath.Join(f.home, ".local/share/Trash")}
	f.diskTrash = trashDir{Dir: filepath.Join(f.disk, ".Trash-"+uid), Disk: "T5", top: f.disk}
	f.sharedTrash = trashDir{Dir: filepath.Join(f.shared, ".Trash", uid), Disk: "Old", top: f.shared}
	for _, td := range []*trashDir{&f.homeTrash, &f.diskTrash, &f.sharedTrash} {
		td.Files = filepath.Join(td.Dir, "files")
		mk(td.Files)
		mk(filepath.Join(td.Dir, "info"))
	}
	if err := os.Chmod(filepath.Join(f.shared, ".Trash"), 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	mountinfo := filepath.Join(root, "mountinfo")
	lines := "30 1 8:1 / " + f.disk + " rw - ext4 /dev/sdb1 rw\n" +
		"31 1 8:2 / " + f.shared + " rw - vfat /dev/sdc1 rw\n"
	if err := os.WriteFile(mountinfo, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	old := mountinfoPath
	mountinfoPath = mountinfo
	t.Cleanup(func() { mountinfoPath = old })
	return f
}

// Something deleted: its file in files/ and its record in info/.
func trashed(t *testing.T, td trashDir, name, origin string, content string) string {
	t.Helper()
	path := filepath.Join(td.Files, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if origin != "" {
		info := "[Trash Info]\nPath=" + origin + "\nDeletionDate=2026-11-05T10:00:00\n"
		if err := os.WriteFile(filepath.Join(td.Dir, "info", name+".trashinfo"), []byte(info), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestFindTrashes(t *testing.T) {
	f := newTrashFixture(t)
	got := findTrashes()
	want := []trashDir{f.homeTrash, f.diskTrash, f.sharedTrash}
	if len(got) != len(want) {
		t.Fatalf("found %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("trash %d: %+v, want %+v", i, got[i], want[i])
		}
	}

	// A shared .Trash without the sticky bit isn't one; a link isn't either.
	if err := os.Chmod(filepath.Join(f.shared, ".Trash"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(f.diskTrash.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.homeTrash.Dir, f.diskTrash.Dir); err != nil {
		t.Fatal(err)
	}
	if got := findTrashes(); len(got) != 1 {
		t.Errorf("found %+v, want only the home one", got)
	}
}

// A disk's Trash whose files/ is a link (to a folder of the home, say) isn't
// one: emptying it must not delete what the link points at.
func TestTrashPartsNotLinks(t *testing.T) {
	f := newTrashFixture(t)
	precious := filepath.Join(f.home, "Documents")
	if err := os.MkdirAll(precious, 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(precious, "keep.txt")
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.diskTrash.Files); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(precious, f.diskTrash.Files); err != nil {
		t.Fatal(err)
	}
	for _, td := range findTrashes() {
		if td.Dir == f.diskTrash.Dir {
			t.Errorf("found %+v, whose files/ is a link", td)
		}
	}
	if r := purge(context.Background(), []string{filepath.Join(f.diskTrash.Files, "keep.txt")}); r.err == "" {
		t.Error("purge went through the link")
	}
	emptyTrashes(context.Background())
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("emptying went through the link: %v", err)
	}
}

func TestListTrashes(t *testing.T) {
	f := newTrashFixture(t)
	trashed(t, f.homeTrash, "a b.txt", filepath.Join(f.home, "Docs/a%20b.txt"), "x")
	trashed(t, f.diskTrash, "photo.jpg", "Photos/photo.jpg", "xyz")
	trashed(t, f.diskTrash, "orphan", "", "")
	lists := listTrashes(context.Background())
	if len(lists) != 3 {
		t.Fatalf("%d lists, want 3", len(lists))
	}
	home := lists[0].Entries
	if len(home) != 1 || home[0].Origin != filepath.Join(f.home, "Docs/a b.txt") || home[0].Deleted != "2026-11-05T10:00:00" {
		t.Errorf("home: %+v", home)
	}
	disk := lists[1]
	if disk.Disk != "T5" || len(disk.Entries) != 2 {
		t.Fatalf("disk: %+v", disk)
	}
	byName := map[string]trashEntry{}
	for _, e := range disk.Entries {
		byName[e.Name] = e
	}
	if e := byName["photo.jpg"]; e.Origin != filepath.Join(f.disk, "Photos/photo.jpg") || e.Size != 3 {
		t.Errorf("relative Path: %+v", e)
	}
	if e := byName["orphan"]; e.Origin != "" || e.Path != filepath.Join(f.diskTrash.Files, "orphan") {
		t.Errorf("no record: %+v", e)
	}
}

func TestTrashSignature(t *testing.T) {
	f := newTrashFixture(t)
	before := trashSignature()
	if trashSignature() != before {
		t.Fatal("the signature changed with nothing done")
	}
	trashed(t, f.diskTrash, "new", "new", "")
	if trashSignature() == before {
		t.Error("the signature didn't change when something was trashed")
	}
}

func TestRestore(t *testing.T) {
	f := newTrashFixture(t)
	// Its folder is gone: made again.
	p1 := trashed(t, f.diskTrash, "photo.jpg", "Photos/photo.jpg", "new")
	// Its name is taken: a number.
	taken := filepath.Join(f.home, "notes.txt")
	if err := os.WriteFile(taken, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	p2 := trashed(t, f.homeTrash, "notes.txt", taken, "mine")
	res := restore(context.Background(), []string{p1, p2}, discardProgress())
	if res.err != "" {
		t.Fatal(res.err)
	}
	want := []string{filepath.Join(f.disk, "Photos/photo.jpg"), filepath.Join(f.home, "notes (2).txt")}
	if strings.Join(res.names, "|") != strings.Join(want, "|") {
		t.Errorf("restored to %q, want %q", res.names, want)
	}
	for _, p := range want {
		if !exists(p) {
			t.Errorf("%s isn't there", p)
		}
	}
	if b, _ := os.ReadFile(taken); string(b) != "other" {
		t.Error("the file that had the name was touched")
	}
	for _, info := range []string{filepath.Join(f.diskTrash.Dir, "info/photo.jpg.trashinfo"), filepath.Join(f.homeTrash.Dir, "info/notes.txt.trashinfo")} {
		if exists(info) {
			t.Errorf("%s stayed", info)
		}
	}
}

func TestRestoreRefuses(t *testing.T) {
	f := newTrashFixture(t)
	orphan := trashed(t, f.diskTrash, "orphan", "", "x")
	if res := restore(context.Background(), []string{orphan}, discardProgress()); !strings.Contains(res.err, "no record") {
		t.Errorf("no record: %+v", res)
	}
	outside := filepath.Join(f.home, "file")
	os.WriteFile(outside, nil, 0o600)
	if res := restore(context.Background(), []string{outside}, discardProgress()); !strings.Contains(res.err, "isn't in the Trash") {
		t.Errorf("outside: %+v", res)
	}
}

func TestPurge(t *testing.T) {
	f := newTrashFixture(t)
	p := trashed(t, f.diskTrash, "old", "old", "x")
	outside := filepath.Join(f.disk, "keep")
	os.WriteFile(outside, nil, 0o600)
	// Inside something deleted, not at the top: refused too.
	inner := filepath.Join(f.diskTrash.Files, "dir", "inner")
	os.MkdirAll(filepath.Dir(inner), 0o700)
	os.WriteFile(inner, nil, 0o600)

	res := purge(context.Background(), []string{p})
	if res.err != "" || exists(p) || exists(filepath.Join(f.diskTrash.Dir, "info/old.trashinfo")) {
		t.Errorf("purge: %+v", res)
	}
	for _, path := range []string{outside, inner, "/", "relative"} {
		if res := purge(context.Background(), []string{path}); res.err == "" {
			t.Errorf("%s: deleted", path)
		}
	}
	if !exists(outside) || !exists(inner) {
		t.Error("something outside the Trash's top went")
	}
}

func TestEmptyTrashes(t *testing.T) {
	f := newTrashFixture(t)
	trashed(t, f.homeTrash, "a", "/x/a", "")
	trashed(t, f.diskTrash, "b", "b", "")
	trashed(t, f.sharedTrash, "c", "c", "")
	// A folder without write permission still goes.
	locked := filepath.Join(f.diskTrash.Files, "locked")
	os.MkdirAll(filepath.Join(locked, "in"), 0o700)
	os.Chmod(locked, 0o500)
	os.WriteFile(filepath.Join(f.homeTrash.Dir, "directorysizes"), nil, 0o600)
	keep := filepath.Join(f.disk, "keep")
	os.WriteFile(keep, nil, 0o600)

	res := emptyTrashes(context.Background())
	if res.err != "" || len(res.names) != 3 {
		t.Fatalf("empty: %+v", res)
	}
	for _, td := range []trashDir{f.homeTrash, f.diskTrash, f.sharedTrash} {
		for _, sub := range []string{"files", "info"} {
			entries, err := os.ReadDir(filepath.Join(td.Dir, sub))
			if err != nil || len(entries) != 0 {
				t.Errorf("%s/%s: %v %v", td.Dir, sub, entries, err)
			}
		}
	}
	if exists(filepath.Join(f.homeTrash.Dir, "directorysizes")) {
		t.Error("directorysizes stayed")
	}
	if !exists(keep) {
		t.Error("something outside the Trash went")
	}
}

func discardProgress() *progress {
	return &progress{rep: &reporter{enc: json.NewEncoder(io.Discard)}}
}

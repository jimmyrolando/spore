package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// `spored files`: the engine of Files' operations (shell/files/FileOps.qml
// starts it as its child). JSON lines both ways, on stdin and stdout:
//
//	→ {"hello":"spored","protocol":1}
//	← {"id":7,"op":"copy","sources":[…],"dest":"/x","policy":"keep"}
//	→ {"id":7,"event":"total","bytes":…,"items":…}
//	→ {"id":7,"event":"progress","bytes":…,"items":…,"current":"name"}
//	→ {"id":7,"event":"done","names":[…],"error":"","code":"","reason":"","canceled":false}
//	← {"op":"cancel","id":7}
//	← {"id":8,"op":"count","path":"/x"}
//	→ {"id":8,"event":"count","count":{"files":…,"folders":…,"bytes":…}}
//	   ("again":true: what an earlier count found, while it's counted again)
//	→ {"id":8,"event":"done","count":{…},"error":"","canceled":false}
//	← {"id":9,"op":"trash","since":"…"}
//	→ {"id":9,"event":"done","trash":[{"dir","files","disk","entries":[…]}],"since":"…"}
//	   ("unchanged":true and no list: nothing changed since `since`)
//	← {"id":10,"op":"restore","paths":[…]}   (also "purge"; "empty" with none)
//
// One job at a time, in the order they come (the queue, and the questions,
// are FileOps'). A count (the quick view's, of a folder) and the Trash's list (trash.go)
// aren't jobs: they start at once, beside the job under way, and goes until it's done or
// canceled. It ends when stdin closes (Files went), canceling the job
// under way. Change `protocol` with any change to the messages: in dev mode
// the QML comes from the checkout and spored from the package, and FileOps
// goes back to its scripts when they don't match.
const filesProtocol = 3

type request struct {
	ID      int      `json:"id"`
	Op      string   `json:"op"`
	Sources []string `json:"sources,omitempty"`
	Dest    string   `json:"dest,omitempty"`
	Policy  string   `json:"policy,omitempty"`
	Path    string   `json:"path,omitempty"`
	Name    string   `json:"name,omitempty"`
	Paths   []string `json:"paths,omitempty"`
	// trash: the list's signature last time.
	Since string `json:"since,omitempty"`
}

type event struct {
	ID      int    `json:"id"`
	Event   string `json:"event"`
	Bytes   int64  `json:"bytes,omitempty"`
	Items   int64  `json:"items,omitempty"`
	Current string `json:"current,omitempty"`
	// done: what it left (the names it placed, made or found), and, if it
	// stopped, why: a message for the user, a code the QML acts on
	// ("exists"), the system's reason ("permission denied").
	Names    []string `json:"names,omitempty"`
	Error    string   `json:"error,omitempty"`
	Code     string   `json:"code,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	Canceled bool     `json:"canceled,omitempty"`
	// count, and its done: what the folder holds so far.
	Count *count `json:"count,omitempty"`
	// count: what an earlier count found, while it's counted again.
	Again bool `json:"again,omitempty"`
	// trash: every Trash and what's in it, and its signature; or unchanged.
	Trash     []trashList `json:"trash,omitempty"`
	Since     string      `json:"since,omitempty"`
	Unchanged bool        `json:"unchanged,omitempty"`
}

// What a job reports on the way: the encoder is shared with the reader's
// hello, so writes are one at a time.
type reporter struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func (r *reporter) send(v any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = r.enc.Encode(v)
}

func runFiles(ctx context.Context, in io.Reader, out io.Writer) {
	rep := &reporter{enc: json.NewEncoder(out)}
	rep.enc.SetEscapeHTML(false)
	rep.send(map[string]any{"hello": "spored", "protocol": filesProtocol})

	known := newFolderCounts()
	jobs := make(chan request, 64)
	var mu sync.Mutex
	running := map[int]context.CancelFunc{}
	queued := map[int]bool{}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for req := range jobs {
			ctx, cancel := context.WithCancel(context.Background())
			mu.Lock()
			canceled := !queued[req.ID]
			delete(queued, req.ID)
			running[req.ID] = cancel
			mu.Unlock()
			if canceled {
				cancel()
			}
			rep.send(runJob(ctx, req, rep, known))
			mu.Lock()
			delete(running, req.ID)
			mu.Unlock()
			cancel()
		}
	}()

	// Read apart, so a signal (ctx) ends it like stdin closing: a read on
	// stdin can't be interrupted.
	lines := make(chan []byte)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(in)
		// Tens of thousands of paths in one request.
		scanner.Buffer(make([]byte, 1<<20), 256<<20)
		for scanner.Scan() {
			line := append([]byte(nil), scanner.Bytes()...)
			select {
			case lines <- line:
			case <-ctx.Done():
				return
			}
		}
	}()
	for {
		var line []byte
		open := false
		select {
		case line, open = <-lines:
		case <-ctx.Done():
		}
		if !open {
			break
		}
		var req request
		if json.Unmarshal(line, &req) != nil {
			continue
		}
		if req.Op == "cancel" {
			mu.Lock()
			if cancel, ok := running[req.ID]; ok {
				cancel()
			}
			delete(queued, req.ID)
			mu.Unlock()
			continue
		}
		if req.Op == "trash" {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rep.send(runTrashList(ctx, req))
			}()
			continue
		}
		if req.Op == "count" {
			ctx, cancel := context.WithCancel(context.Background())
			mu.Lock()
			running[req.ID] = cancel
			mu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				rep.send(runCount(ctx, req, rep, known))
				mu.Lock()
				delete(running, req.ID)
				mu.Unlock()
				cancel()
			}()
			continue
		}
		mu.Lock()
		queued[req.ID] = true
		mu.Unlock()
		jobs <- req
	}

	// Files went: what's under way stops (and cleans up after itself).
	mu.Lock()
	for _, cancel := range running {
		cancel()
	}
	for id := range queued {
		delete(queued, id)
	}
	mu.Unlock()
	close(jobs)
	wg.Wait()
}

// The progress of a job, sent at most every 200 ms (and always the last).
type progress struct {
	rep     *reporter
	id      int
	bytes   int64
	items   int64
	current string
	last    time.Time
}

func (p *progress) add(bytes, items int64, current string) {
	p.bytes += bytes
	p.items += items
	if current != "" {
		p.current = current
	}
	if now := time.Now(); now.Sub(p.last) >= 200*time.Millisecond {
		p.last = now
		p.flush()
	}
}

func (p *progress) flush() {
	p.rep.send(event{ID: p.id, Event: "progress", Bytes: p.bytes, Items: p.items, Current: p.current})
}

func runJob(ctx context.Context, req request, rep *reporter, known *folderCounts) event {
	done := event{ID: req.ID, Event: "done"}
	// The folders it changes weigh something else now: before (a count
	// beside it would keep what it saw) and after.
	if req.Op != "check" {
		known.forget(changed(req)...)
		defer known.forget(changed(req)...)
	}
	var res result
	switch req.Op {
	case "check":
		res = check(req.Sources, req.Dest)
	case "copy", "move":
		p := &progress{rep: rep, id: req.ID}
		res = transfer(ctx, req.Op, req.Sources, req.Dest, req.Policy, func(bytes, items int64) {
			rep.send(event{ID: req.ID, Event: "total", Bytes: bytes, Items: items})
		}, p)
		p.flush()
	case "rename":
		res = rename(req.Path, req.Name)
	case "mkdir":
		res = newFolder(req.Dest)
	case "remove":
		res = remove(ctx, req.Paths)
	case "restore":
		p := &progress{rep: rep, id: req.ID}
		res = restore(ctx, req.Paths, p)
		p.flush()
	case "purge":
		res = purge(ctx, req.Paths)
	case "empty":
		res = emptyTrashes(ctx)
	default:
		res = result{err: "Unknown operation " + req.Op}
	}
	done.Names = res.names
	done.Error = res.err
	done.Code = res.code
	done.Reason = res.reason
	done.Canceled = res.canceled
	return done
}

// The Trash's list, unless nothing changed since the last one.
func runTrashList(ctx context.Context, req request) event {
	done := event{ID: req.ID, Event: "done"}
	since := trashSignature()
	if req.Since != "" && req.Since == since {
		done.Unchanged = true
		return done
	}
	done.Trash = listTrashes(ctx)
	done.Since = since
	return done
}

// A folder counted before: its numbers at once, and no others until the
// new count is done (they would grow from zero up to them again).
func runCount(ctx context.Context, req request, rep *reporter, known *folderCounts) event {
	seen := func(c count) {
		rep.send(event{ID: req.ID, Event: "count", Count: &c})
	}
	if c, ok := known.get(req.Path); ok {
		rep.send(event{ID: req.ID, Event: "count", Count: &c, Again: true})
		seen = func(count) {}
	}
	c, err := countFolder(ctx, req.Path, seen)
	done := event{ID: req.ID, Event: "done", Count: &c}
	if err == nil {
		known.put(req.Path, c)
	}
	if errors.Is(err, errVirtual) {
		// No numbers: the quick view says only that it's a folder.
		done.Count = nil
	} else if ctx.Err() != nil {
		done.Canceled = true
	} else if err != nil {
		done.Reason = reasonOf(err)
		done.Error = "Couldn't read " + quoted(req.Path) + ": " + done.Reason
	}
	return done
}

// Where a job changes things.
func changed(req request) []string {
	paths := append([]string{req.Dest, req.Path}, req.Sources...)
	paths = append(paths, req.Paths...)
	if req.Op == "rename" && req.Path != "" {
		paths = append(paths, filepath.Join(filepath.Dir(req.Path), req.Name))
	}
	return paths
}

// A job's end: see event.
type result struct {
	names    []string
	err      string
	code     string
	reason   string
	canceled bool
}

func filesMain() {
	// Files killed, or the session ending: stdout gone mustn't kill it
	// (SIGPIPE) mid-copy, and a signal stops it like stdin closing, so a
	// copy under way removes its hidden temporary instead of leaving it.
	signal.Ignore(syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer stop()
	runFiles(ctx, os.Stdin, os.Stdout)
}

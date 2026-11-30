package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

type duplicateGroup struct {
	Label string   `json:"label"`
	IDs   []string `json:"ids"`
	Size  int64    `json:"size,omitempty"`
}
type duplicateReport struct {
	State      string           `json:"state"`
	Started    string           `json:"started,omitempty"`
	Total      int              `json:"total"`
	Candidates int              `json:"candidates"`
	Checked    int              `json:"checked"`
	Skipped    int              `json:"skipped"`
	Exact      []duplicateGroup `json:"exact,omitempty"`
	Possible   []duplicateGroup `json:"possible,omitempty"`
}
type duplicateJob struct {
	mu     sync.Mutex
	report duplicateReport
	cancel context.CancelFunc
}

func (j *duplicateJob) snapshot() duplicateReport {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.report // final result slices are immutable once published
}
func (a *App) duplicateStatus(w http.ResponseWriter, r *http.Request) {
	a.duplicateMu.Lock()
	j := a.duplicateJob
	a.duplicateMu.Unlock()
	if j == nil {
		respond(w, duplicateReport{State: "idle"})
		return
	}
	respond(w, j.snapshot())
}
func (a *App) duplicateStart(w http.ResponseWriter, r *http.Request) {
	a.duplicateMu.Lock()
	defer a.duplicateMu.Unlock()
	if j := a.duplicateJob; j != nil && j.snapshot().State == "running" {
		respond(w, j.snapshot())
		return
	}
	a.mu.RLock()
	ts := make([]Track, 0, len(a.tracks))
	for _, t := range a.tracks {
		ts = append(ts, t)
	}
	a.mu.RUnlock()
	if e := a.applyMetadata(ts); e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	j := &duplicateJob{report: duplicateReport{State: "running", Started: time.Now().UTC().Format(time.RFC3339), Total: len(ts)}, cancel: cancel}
	a.duplicateJob = j
	go a.runDuplicateJob(ctx, j, ts)
	respond(w, j.snapshot())
}
func (a *App) duplicateCancel(w http.ResponseWriter, r *http.Request) {
	a.duplicateMu.Lock()
	j := a.duplicateJob
	a.duplicateMu.Unlock()
	if j == nil {
		respond(w, duplicateReport{State: "idle"})
		return
	}
	j.cancel()
	respond(w, j.snapshot())
}
func (a *App) runDuplicateJob(ctx context.Context, j *duplicateJob, ts []Track) {
	defer j.cancel()
	bySize := map[int64][]Track{}
	byTags := map[[2]string][]Track{}
	for _, t := range ts {
		if ctx.Err() != nil {
			j.mu.Lock()
			j.report.State = "cancelled"
			j.mu.Unlock()
			return
		}
		bySize[t.Size] = append(bySize[t.Size], t)
		key := [2]string{normalizeDuplicateTag(t.Author), normalizeDuplicateTag(t.Title)}
		if key[0] != "" && key[1] != "" {
			byTags[key] = append(byTags[key], t)
		}
	}
	candidates := 0
	for _, xs := range bySize {
		if len(xs) > 1 {
			candidates += len(xs)
		}
	}
	j.mu.Lock()
	j.report.Candidates = candidates
	j.mu.Unlock()
	exact := []duplicateGroup{}
	possible := []duplicateGroup{}
	buf := make([]byte, 128<<10)
	for size, xs := range bySize {
		if len(xs) < 2 {
			continue
		}
		hashes := map[string][]Track{}
		for _, t := range xs {
			if ctx.Err() != nil {
				break
			}
			sum, e := a.hashDuplicate(ctx, t, buf)
			j.mu.Lock()
			j.report.Checked++
			if e != nil {
				j.report.Skipped++
			}
			j.mu.Unlock()
			if e == nil {
				hashes[sum] = append(hashes[sum], t)
			}
		}
		if ctx.Err() != nil {
			break
		}
		for sum, tracks := range hashes {
			if len(tracks) > 1 {
				exact = append(exact, duplicateGroup{Label: sum, IDs: duplicateIDs(tracks), Size: size})
			}
		}
	}
	if ctx.Err() == nil {
		for _, xs := range byTags {
			if ctx.Err() != nil {
				break
			}
			if len(xs) < 2 {
				continue
			}
			formats := map[string]bool{}
			for _, t := range xs {
				formats[t.Format] = true
			}
			if len(formats) < 2 {
				continue
			}
			sort.Slice(xs, func(i, j int) bool { return xs[i].ID < xs[j].ID })
			possible = append(possible, duplicateGroup{Label: xs[0].Author + " — " + xs[0].Title, IDs: duplicateIDs(xs)})
		}
	}
	sort.Slice(exact, func(i, j int) bool {
		if len(exact[i].IDs) != len(exact[j].IDs) {
			return len(exact[i].IDs) > len(exact[j].IDs)
		}
		return exact[i].Label < exact[j].Label
	})
	sort.Slice(possible, func(i, j int) bool {
		if possible[i].Label != possible[j].Label {
			return possible[i].Label < possible[j].Label
		}
		return possible[i].IDs[0] < possible[j].IDs[0]
	})
	j.mu.Lock()
	defer j.mu.Unlock()
	if ctx.Err() != nil {
		j.report.State = "cancelled"
		return
	}
	j.report.Exact = exact
	j.report.Possible = possible
	j.report.State = "done"
}
func normalizeDuplicateTag(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}
func duplicateIDs(ts []Track) []string {
	ids := make([]string, len(ts))
	for i, t := range ts {
		ids[i] = t.ID
	}
	sort.Strings(ids)
	return ids
}
func (a *App) hashDuplicate(ctx context.Context, t Track, buf []byte) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	root := a.roots[t.Source]
	if root == nil {
		return "", os.ErrNotExist
	}
	initial, e := root.Lstat(t.Path)
	if e != nil || !initial.Mode().IsRegular() || initial.Size() != t.Size {
		return "", errors.New("file changed or missing")
	}
	f, e := root.Open(t.Path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil || !os.SameFile(initial, before) || before.Size() != t.Size || !before.Mode().IsRegular() {
		return "", errors.New("file changed")
	}
	h := sha256.New()
	var total int64
	for {
		if e := ctx.Err(); e != nil {
			return "", e
		}
		n, e := f.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > t.Size {
				return "", errors.New("file grew")
			}
			h.Write(buf[:n])
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", e
		}
		if n == 0 {
			return "", io.ErrNoProgress
		}
	}
	after, e := f.Stat()
	current, ce := root.Lstat(t.Path)
	if e != nil || ce != nil || total != t.Size || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) || !current.Mode().IsRegular() || !os.SameFile(before, current) || current.Size() != before.Size() || !current.ModTime().Equal(before.ModTime()) {
		return "", errors.New("file changed during hashing")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"
)

type archiveStatus struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	State   string    `json:"state"`
	Entries int       `json:"entries"`
	Indexed int       `json:"indexed"`
	Report  zipReport `json:"report"`
	Error   string    `json:"error,omitempty"`
}
type archiveJob struct {
	mu     sync.Mutex
	status archiveStatus
	cancel context.CancelFunc
}

func (j *archiveJob) snapshot() archiveStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.status
	s.Report.Warnings = append([]string(nil), s.Report.Warnings...)
	return s
}
func (j *archiveJob) progress(r zipReport, entries int, phase string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.status.Report = r
	j.status.Report.Warnings = append([]string(nil), r.Warnings...)
	if phase == "indexing" {
		j.status.Indexed = entries
	} else {
		j.status.Entries = entries
	}
	j.status.State = phase
}
func (a *App) archiveCurrent() *archiveJob {
	a.archiveMu.Lock()
	defer a.archiveMu.Unlock()
	return a.archiveJob
}
func (a *App) archiveStatus(w http.ResponseWriter, r *http.Request) {
	j := a.archiveCurrent()
	if j == nil {
		respond(w, archiveStatus{State: "idle"})
		return
	}
	respond(w, j.snapshot())
}
func (a *App) archiveCancel(w http.ResponseWriter, r *http.Request) {
	j := a.archiveCurrent()
	if j == nil || j.snapshot().ID != r.PathValue("id") {
		http.NotFound(w, r)
		return
	}
	j.cancel()
	respond(w, j.snapshot())
}
func (a *App) startArchive(name string, run func(context.Context, http.ResponseWriter, *archiveJob), cleanup func()) (*archiveJob, bool) {
	a.archiveMu.Lock()
	defer a.archiveMu.Unlock()
	if j := a.archiveJob; j != nil {
		switch j.snapshot().State {
		case "extracting", "indexing", "publishing":
			return nil, false
		}
	}
	id, e := randomName()
	if e != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	j := &archiveJob{status: archiveStatus{ID: id, Name: name, State: "extracting"}, cancel: cancel}
	a.archiveJob = j
	go func() {
		defer cancel()
		w := httptest.NewRecorder()
		run(ctx, w, j)
		cleanup()
		j.mu.Lock()
		defer j.mu.Unlock()
		if w.Code == 200 && w.Body.Len() > 0 && json.Unmarshal(w.Body.Bytes(), &j.status.Report) == nil {
			j.status.State = "done"
			return
		}
		if ctx.Err() != nil {
			j.status.State = "cancelled"
			return
		}
		j.status.State = "failed"
		var x struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &x)
		j.status.Error = x.Error
		if x.Error == "" {
			j.status.Error = "Импорт не завершён"
		}
	}()
	return j, true
}

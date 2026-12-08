package main

import (
	"encoding/json"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAudioAudit(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	a := setup(t)
	root := a.roots["music"]
	if out, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", filepath.Join(root.Name(), "tone.wav")).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if err := root.WriteFile("bad.mp3", []byte("not music"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.scan(); err != nil {
		t.Fatal(err)
	}
	call := func(name string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/admin/check-audio", nil)
		r.SetPathValue("id", trackID("music", name))
		w := httptest.NewRecorder()
		a.checkAudio(w, r)
		return w
	}
	w := call("tone.wav")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var result map[string]float64
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result["seconds"] < 0.9 || result["rms"] <= 0 {
		t.Fatal(result, err)
	}
	if w = call("bad.mp3"); w.Code != 422 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = call("absent.mp3"); w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
	a.slots <- struct{}{}
	a.slots <- struct{}{}
	if w = call("tone.wav"); w.Code != 503 {
		t.Fatal(w.Code, w.Body.String())
	}
}

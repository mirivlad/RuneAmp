package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSubsongReferences(t *testing.T) {
	a := setup(t)
	b := make([]byte, 150)
	copy(b, "PSID")
	binary.BigEndian.PutUint16(b[4:], 2)
	binary.BigEndian.PutUint16(b[6:], 124)
	binary.BigEndian.PutUint16(b[14:], 3)
	binary.BigEndian.PutUint16(b[16:], 2)
	copy(b[22:], "Test tone")
	copy(b[54:], "RuneAmp")
	binary.BigEndian.PutUint16(b[118:], 0x20)
	f0, e := a.roots["music"].OpenFile("test.sid", os.O_CREATE|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f0.Write(b); e != nil {
		t.Fatal(e)
	}
	f0.Close()
	if err := a.scan(); err != nil {
		t.Fatal(err)
	}
	id := trackID("music", "test.sid")
	track := a.tracks[id]
	if track.Songs != 3 || track.DefaultSong != 2 || track.Song != 2 || track.Chip != "MOS 8580" || track.Title != "Test tone" || len(a.tracks) != 1 {
		t.Fatal(track)
	}
	v, ok := a.lookupTrackLocked(id + "~3")
	if !ok || v.Song != 3 || v.Path != track.Path || v.ID != id+"~3" {
		t.Fatal(v, ok)
	}
	for _, x := range []string{"~0", "~4", "~01", "~257", "~1~2"} {
		if _, ok := a.lookupTrackLocked(id + x); ok {
			t.Fatal(x)
		}
	}
	actual, f, e := a.get(id + "~3")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if n, e := a.validatedSong(actual, f); n != 3 || e != nil {
		t.Fatal(n, e)
	}
	r := httptest.NewRequest("PUT", "/api/playlists", strings.NewReader(`{"name":"subs","ids":["`+id+`~3","`+id+`"]}`))
	w := httptest.NewRecorder()
	a.savePlaylist(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var p Playlist
	if e = json.Unmarshal(w.Body.Bytes(), &p); e != nil || len(p.IDs) != 2 || p.IDs[0] != id+"~3" {
		t.Fatal(p, e)
	}
	share, e := a.resolveShare(shareRecord{Kind: "track", Target: id + "~3"})
	if e != nil || len(share.Tracks) != 1 || share.Tracks[0].Song != 3 {
		t.Fatal(share, e)
	}
	delete(a.tracks, id)
	if _, ok = a.lookupTrackLocked(id + "~3"); ok {
		t.Fatal("orphaned variant")
	}
}
func TestSongHeaders(t *testing.T) {
	for _, fmt := range []string{"ay", "nsf", "gbs"} {
		b := make([]byte, 128)
		switch fmt {
		case "ay":
			copy(b, "ZXAYEMUL")
			b[16] = 4
			b[17] = 2
		case "nsf":
			copy(b, "NESM\x1a")
			b[6] = 5
			b[7] = 3
		case "gbs":
			copy(b, "GBS\x01")
			b[4] = 5
			b[5] = 3
		}
		track := Track{Format: fmt, Size: 128}
		songHeader(&track, b)
		if track.Songs != 5 || track.DefaultSong != 3 {
			t.Fatal(fmt, track)
		}
	}
}

func TestSIDStreamIntegration(t *testing.T) {
	renderer, e := exec.LookPath("runeamp-sid")
	if e != nil {
		t.Skip("native SID renderer not built")
	}
	if _, e = exec.LookPath("ffmpeg"); e != nil {
		t.Skip("FFmpeg unavailable")
	}
	temp := filepath.Join(t.TempDir(), "tone.sid")
	if out, e := exec.Command("python3", "../../third_party/sid/test.py", renderer, temp).CombinedOutput(); e != nil {
		t.Fatalf("fixture: %v %s", e, out)
	}
	b, e := os.ReadFile(temp)
	if e != nil {
		t.Fatal(e)
	}
	a := setup(t)
	f, e := a.roots["music"].OpenFile("tone.sid", os.O_CREATE|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.Write(b); e != nil {
		t.Fatal(e)
	}
	f.Close()
	if e = a.scan(); e != nil {
		t.Fatal(e)
	}
	id := trackID("music", "tone.sid")
	t.Setenv("RUNEAMP_SID_SECONDS", "2")
	var pcm [2][]byte
	for i, suffix := range []string{"", "~2"} {
		r := httptest.NewRequest("GET", "/api/stream/"+id+suffix, nil)
		r.SetPathValue("id", id+suffix)
		w := httptest.NewRecorder()
		a.stream(w, r)
		if w.Code != 200 || w.Header().Get("Content-Type") != "audio/mpeg" || w.Body.Len() < 20000 {
			t.Fatal(w.Code, w.Body.Len())
		}
		cmd := exec.Command("ffmpeg", "-v", "error", "-f", "mp3", "-i", "pipe:0", "-f", "s16le", "pipe:1")
		cmd.Stdin = bytes.NewReader(w.Body.Bytes())
		pcm[i], e = cmd.Output()
		if e != nil || len(pcm[i]) < 300000 {
			t.Fatal(e, len(pcm[i]))
		}
	}
	if bytes.Equal(pcm[0], pcm[1]) {
		t.Fatal("different subsongs decoded to identical PCM")
	}
}

package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"math/rand"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStationStartStream(t *testing.T) {
	a := setup(t)
	for i := 0; i < 80; i++ {
		tr, _ := makeTrack("music", strings.Repeat("x", i+1)+".pt3", 100)
		a.tracks[tr.ID] = tr
	}
	if e := a.initStations(); e != nil {
		t.Fatal(e)
	}
	s := Station{ID: "test", Name: "Test", Public: true, Formats: []string{"pt3"}, Profile: "discovery"}
	raw, _ := json.Marshal(s)
	if _, e := a.db.Exec("INSERT INTO stations VALUES(?,?,1)", s.ID, string(raw)); e != nil {
		t.Fatal(e)
	}
	excluded := trackID("music", "x.pt3")
	for _, encoding := range []string{"gzip", "gzip;q=0", ""} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/stations/test/start", strings.NewReader(`{"dislikes":["`+excluded+`"]}`))
		r.SetPathValue("id", "test")
		r.Header.Set("Accept-Encoding", encoding)
		a.stationStart(w, r)
		if w.Code != 200 || !w.Flushed {
			t.Fatal(w.Code, w.Flushed, w.Body.String())
		}
		var reader *bufio.Reader
		if encoding == "gzip" {
			if w.Header().Get("Content-Encoding") != "gzip" {
				t.Fatal(w.Header())
			}
			z, e := gzip.NewReader(w.Body)
			if e != nil {
				t.Fatal(e)
			}
			defer z.Close()
			reader = bufio.NewReader(z)
		} else {
			if w.Header().Get("Content-Encoding") != "" {
				t.Fatal(w.Header())
			}
			reader = bufio.NewReader(w.Body)
		}
		line, e := reader.ReadBytes('\n')
		if e != nil {
			t.Fatal(e)
		}
		var h stationStartHeader
		if json.Unmarshal(line, &h) != nil || h.First == nil || h.Count != 79 || h.Profile != "discovery" || h.First.ID == excluded {
			t.Fatal(string(line))
		}
		var pool []Track
		if e = json.NewDecoder(reader).Decode(&pool); e != nil || len(pool) != h.Count {
			t.Fatal(e, len(pool))
		}
		found := false
		for _, tr := range pool {
			if tr.ID == excluded {
				t.Fatal("disliked track")
			}
			if tr.ID == h.First.ID {
				found = true
			}
		}
		if !found {
			t.Fatal("first missing from full queue")
		}
	}
}
func TestStationInitialWholePool(t *testing.T) {
	ts := make([]Track, 200)
	for i := range ts {
		ts[i].ID = strings.Repeat("a", i+1)
	}
	rng := rand.New(rand.NewSource(42))
	seen := map[int]bool{}
	for i := 0; i < 2000; i++ {
		seen[stationInitial(ts, stationTaste{}, "balanced", rng)] = true
	}
	if len(seen) < 190 || !seen[199] {
		t.Fatal("initial selection not distributed over full pool", len(seen))
	}
}

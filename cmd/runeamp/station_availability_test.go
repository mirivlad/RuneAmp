package main

import (
	"fmt"
	"reflect"
	"testing"
)

func TestStationAvailabilityMatchesSelection(t *testing.T) {
	tracks := []Track{{ID: "a", Name: "alpha", Path: "ZX/sub/alpha.pt3", Format: "pt3"}, {ID: "b", Name: "beta", Path: "C64/beta.sid", Format: "sid", Metadata: Metadata{Author: "Artist"}}, {ID: "c", Name: "gamma", Path: "gamma.mod", Format: "mod"}}
	stations := []Station{{Name: "all"}, {Name: "sub", Folder: "ZX/sub"}, {Name: "ancestor", Folder: "ZX"}, {Name: "not a folder", Folder: "C"}, {Name: "artist", Author: " ARTIST "}, {Name: "format", Formats: []string{"mod", "sid"}}, {Name: "family", Family: "chiptune"}, {Name: "query", Query: "ALPHA"}, {Name: "wrong", Formats: []string{"sid"}, Query: "alpha"}, {Name: "empty", Formats: []string{"wav"}}}
	want := []string{}
	for _, s := range stations {
		for _, tr := range tracks {
			if stationMatches(tr, s) {
				want = append(want, s.Name)
				break
			}
		}
	}
	got := []string{}
	for _, s := range stationsWithTracks(stations, tracks) {
		got = append(got, s.Name)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got, want)
	}
}
func BenchmarkStationAvailability90k(b *testing.B) {
	tracks := make([]Track, 90000)
	for i := range tracks {
		tracks[i] = Track{Name: fmt.Sprintf("track-%d", i), Path: fmt.Sprintf("archive/%d/track-%d.pt3", i%100, i), Format: "pt3", Metadata: Metadata{Author: fmt.Sprintf("author-%d", i%100)}}
	}
	stations := make([]Station, 500)
	for i := range stations {
		stations[i] = Station{Name: fmt.Sprint(i), Author: fmt.Sprintf("author-%d", i), Query: "track"}
		if i%10 == 0 {
			stations[i].Author = ""
			stations[i].Query = "missing phrase"
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copyStations := append([]Station(nil), stations...)
		stationsWithTracks(copyStations, tracks)
	}
}

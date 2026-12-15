package main

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
)

// Compress JSON only when the client supports it. Audio and archive responses
// are deliberately not passed through this helper.
func acceptsGzip(r *http.Request) bool {
	for _, item := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		parts := strings.Split(item, ";")
		if !strings.EqualFold(strings.TrimSpace(parts[0]), "gzip") {
			continue
		}
		q := 1.0
		for _, p := range parts[1:] {
			k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
			if ok && k == "q" {
				n, e := strconv.ParseFloat(v, 64)
				if e != nil {
					return false
				}
				q = n
			}
		}
		return q > 0 && q <= 1
	}
	return false
}
func jsonWriter(w http.ResponseWriter, r *http.Request, contentType string) (io.Writer, func() error, func() error) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Add("Vary", "Accept-Encoding")
	flush := func() error { return http.NewResponseController(w).Flush() }
	if !acceptsGzip(r) {
		return w, flush, func() error { return nil }
	}
	z, _ := gzip.NewWriterLevel(w, 4)
	w.Header().Set("Content-Encoding", "gzip")
	return z, func() error {
		if e := z.Flush(); e != nil {
			return e
		}
		return flush()
	}, z.Close
}
func compressedJSON(w http.ResponseWriter, r *http.Request, v any) {
	out, _, close := jsonWriter(w, r, "application/json")
	defer close()
	_ = json.NewEncoder(out).Encode(v)
}

type stationTaste struct {
	Likes    []string       `json:"likes"`
	Dislikes []string       `json:"dislikes"`
	Recent   []string       `json:"recent"`
	Plays    map[string]int `json:"plays"`
}
type stationWeights struct{ like, unheard, rare float64 }

var stationProfiles = map[string]stationWeights{
	"balanced": {3, 2, 1}, "discovery": {1.5, 6, 2}, "favorites": {7, 1.2, .5},
}

func stationInitial(ts []Track, p stationTaste, profile string, rng *rand.Rand) int {
	if len(ts) == 0 {
		return -1
	}
	w, ok := stationProfiles[profile]
	if !ok {
		return rng.Intn(len(ts))
	}
	likes, recent := map[string]bool{}, map[string]bool{}
	for _, id := range p.Likes {
		likes[id] = true
	}
	for i, id := range p.Recent {
		if i >= 12 {
			break
		}
		recent[id] = true
	}
	// Same distinct uniform sample (Floyd's algorithm) and weights as
	// chooseShuffleSlot, with no preceding author on a new station.
	n := min(64, len(ts))
	slots := make([]int, 0, n)
	seen := map[int]bool{}
	for i := len(ts) - n; i < len(ts); i++ {
		j := rng.Intn(i + 1)
		if seen[j] {
			j = i
		}
		seen[j] = true
		slots = append(slots, j)
	}
	weights := make([]float64, n)
	total := 0.0
	for i, j := range slots {
		id := ts[j].ID
		plays := max(0, p.Plays[id])
		v := 1 + w.rare/(1+float64(plays))
		if likes[id] {
			v *= w.like
		}
		if plays == 0 && !recent[id] {
			v *= w.unheard
		}
		if recent[id] {
			v *= .2
		}
		weights[i] = v
		total += v
	}
	draw := rng.Float64() * total
	for i, v := range weights {
		draw -= v
		if draw < 0 {
			return slots[i]
		}
	}
	return slots[n-1]
}

type stationStartHeader struct {
	First   *Track `json:"first"`
	Count   int    `json:"count"`
	Profile string `json:"profile"`
}

func (a *App) stationStart(w http.ResponseWriter, r *http.Request) {
	var p stationTaste
	if !readQuery(w, r, &p, 2<<20) {
		return
	}
	if len(p.Likes) > 1000 || len(p.Dislikes) > 1000 || len(p.Recent) > 1000 || len(p.Plays) > 10000 {
		fail(w, 400, "Слишком много предпочтений")
		return
	}
	s, ok := a.publishedStation(w, r)
	if !ok {
		return
	}
	role := a.rightsRole(r)
	if role == "admin" {
		role = "guest"
	}
	ts, e := a.selectStationRole(s, role)
	if e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	disliked := map[string]bool{}
	for _, id := range p.Dislikes {
		disliked[id] = true
	}
	pool := ts[:0]
	for _, t := range ts {
		if !disliked[t.ID] {
			pool = append(pool, t)
		}
	}
	if r.Context().Err() != nil {
		return
	}
	// One consistent selection snapshot. Send the first complete track and
	// flush before serializing/sorting the large remainder.
	header := stationStartHeader{Count: len(pool), Profile: s.Profile}
	if i := stationInitial(pool, p, s.Profile, rand.New(rand.NewSource(rand.Int63()))); i >= 0 {
		first := pool[i]
		header.First = &first
	}
	w.Header().Set("X-Accel-Buffering", "no")
	out, flush, close := jsonWriter(w, r, "application/x-ndjson")
	defer close()
	enc := json.NewEncoder(out)
	if enc.Encode(header) != nil || flush() != nil || r.Context().Err() != nil {
		return
	}
	sortTracks(pool)
	// A single final array makes truncation detectable, while the first
	// record is already available to the player. No per-user server cache.
	_ = enc.Encode(pool)
}

package main

import (
	"path"
	"strings"
)

// Reuse a single role-filtered snapshot. Index only selectors used in the
// station list, and test the smallest matching bucket first. Query-only
// stations reuse the normalized searchable text rather than allocating it
// for every station/track pair.
func stationsWithTracks(stations []Station, tracks []Track) []Station {
	type key struct{ field, value string }
	wanted := map[string]bool{}
	selectors := func(s Station) []key {
		keys := []key{}
		if len(s.Formats) == 1 {
			keys = append(keys, key{"format", s.Formats[0]})
		}
		if s.Family != "" {
			keys = append(keys, key{"family", s.Family})
		}
		if s.Folder != "" {
			keys = append(keys, key{"folder", s.Folder})
		}
		for _, f := range []struct{ k, v string }{{"author", s.Author}, {"platform", s.Platform}, {"chip", s.Chip}, {"group", s.Group}, {"year", s.Year}} {
			if f.v != "" {
				keys = append(keys, key{f.k, queryNorm(f.v)})
			}
		}
		return keys
	}
	filters := make([][]key, len(stations))
	needQuery := false
	for i, s := range stations {
		filters[i] = selectors(s)
		for _, k := range filters[i] {
			wanted[k.field] = true
		}
		needQuery = needQuery || s.Query != ""
	}
	index := map[key][]int{}
	full := make([]int, len(tracks))
	var haystack []string
	if needQuery {
		haystack = make([]string, len(tracks))
	}
	for i, t := range tracks {
		full[i] = i
		for f := range wanted {
			switch f {
			case "format":
				k := key{f, t.Format}
				index[k] = append(index[k], i)
			case "family":
				k := key{f, formatInfo(t.Format).Family}
				index[k] = append(index[k], i)
			case "folder":
				for p := path.Dir(t.Path); p != "." && p != "/"; p = path.Dir(p) {
					k := key{f, p}
					index[k] = append(index[k], i)
				}
			default:
				v := trackField(t, f)
				if f == "platform" || f == "chip" {
					v = stationTag(t, f)
				}
				k := key{f, queryNorm(v)}
				index[k] = append(index[k], i)
			}
		}
		if needQuery {
			haystack[i] = strings.ToLower(strings.Join([]string{t.Name, t.Path, t.Title, t.Author, t.Group, t.Platform, t.Chip, t.Year}, " "))
		}
	}
	out := stations[:0]
	for i, s := range stations {
		candidates := full
		for _, k := range filters[i] {
			if bucket := index[k]; len(bucket) < len(candidates) {
				candidates = bucket
			}
		}
		query := queryNorm(s.Query)
		s.Query = ""
		for _, j := range candidates {
			if query != "" && !strings.Contains(haystack[j], query) {
				continue
			}
			if stationMatches(tracks[j], s) {
				out = append(out, stations[i])
				break
			}
		}
	}
	return out
}

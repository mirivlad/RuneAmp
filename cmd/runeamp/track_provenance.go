package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// Historical identity evidence is not a rights grant and is deliberately
// separate from archiveHint. It never participates in automaticRight.
type trackProvenance struct {
	Provider string `json:"provider"`
	Source   string `json:"source"`
	Method   string `json:"method"`
	Updated  int64  `json:"updated"`
}

func provenances(r rightsSearchResult) []trackProvenance {
	var out []trackProvenance
	for _, h := range r.External {
		if h.TrustedManifest > 0 {
			continue
		}
		if h.Source == "" || !validRightsURL(h.Source) {
			continue
		}
		if h.Status != "identity" && h.Status != "candidate" && h.Status != "no-license" {
			continue
		}
		method := ""
		if h.Exact {
			method = "SHA-256 · подтверждён оригинал"
		} else {
			for _, m := range []string{"По SHA-256", "По MD5"} {
				if strings.HasPrefix(h.Text, m+" ·") || h.Text == m {
					method = m
					break
				}
			}
		}
		if method != "" {
			out = append(out, trackProvenance{trimRightsText(h.Provider, 100), h.Source, method, r.Updated})
		}
	}
	return out
}

// Capture previous journal evidence before it is replaced, even for
// upgraded installations. Keep only hash-bound identities, not old license
// claims or metadata-only guesses. Bound storage per physical track.
func rememberTrackProvenance(tx *sql.Tx, r *rightsSearchResult, oldHash, oldRaw string) error {
	hash := r.Hash
	if hash == "" {
		hash = oldHash
	}
	if hash == "" {
		return nil
	}
	fresh := provenances(*r)
	if oldHash == hash && oldRaw != "" {
		var old rightsSearchResult
		if json.Unmarshal([]byte(oldRaw), &old) == nil {
			fresh = append(fresh, provenances(old)...)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	var raw string
	var previous []trackProvenance
	e := tx.QueryRow("SELECT sources FROM rights_track_provenance WHERE track_id=? AND hash=?", r.ID, hash).Scan(&raw)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	_ = json.Unmarshal([]byte(raw), &previous)
	var all []trackProvenance
	seen := map[string]bool{}
	for _, p := range append(fresh, previous...) {
		if len(all) >= 30 {
			break
		}
		k := p.Provider + "\x00" + p.Source + "\x00" + p.Method
		if seen[k] {
			continue
		}
		seen[k] = true
		all = append(all, p)
	}
	b, e := json.Marshal(all)
	if e != nil {
		return e
	}
	_, e = tx.Exec(`INSERT INTO rights_track_provenance(track_id,hash,sources) VALUES(?,?,?)
 ON CONFLICT(track_id) DO UPDATE SET hash=excluded.hash,sources=excluded.sources`, r.ID, hash, string(b))
	return e
}

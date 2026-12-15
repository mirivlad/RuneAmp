package main

import (
	"bytes"
	"encoding/binary"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmbeddedRightsAudioTags(t *testing.T) {
	if _, e := exec.LookPath("ffmpeg"); e != nil {
		t.Skip("ffmpeg unavailable")
	}
	a := setup(t)
	for _, format := range []string{"mp3", "flac", "ogg", "opus", "m4a", "wav"} {
		t.Run(format, func(t *testing.T) {
			name := "tone." + format
			field := "license"
			if format == "m4a" || format == "wav" {
				field = "copyright"
			}
			cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-metadata", field+"=CC-BY-4.0", filepath.Join(a.roots["music"].Name(), name))
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Fatalf("%v: %s", e, b)
			}
			if e := a.scan(); e != nil {
				t.Fatal(e)
			}
			tr, ok := a.tracks[trackID("music", name)]
			if !ok {
				t.Fatal("track missing")
			}
			got := a.localRightsCandidates(tr, map[string]*licenseCandidate{})
			if len(got) != 1 || got[0].License != "CC-BY-4.0" || !strings.Contains(got[0].Source, "[тег ") {
				t.Fatal(format, got)
			}
			if _, ok := automaticRight(tr, got, nil); ok {
				t.Fatal("embedded tag alone authorized automatic publication")
			}
		})
	}
}
func TestEmbeddedRightsConflicts(t *testing.T) {
	var frames bytes.Buffer
	for _, v := range []string{"LICENSE\x00CC0-1.0", "LICENSE\x00CC-BY-4.0", "LICENSE\x00Custom terms"} {
		body := append([]byte{3}, []byte(v)...)
		frames.WriteString("TXXX")
		binary.Write(&frames, binary.BigEndian, uint32(len(body)))
		frames.Write([]byte{0, 0})
		frames.Write(body)
	}
	n := frames.Len()
	data := append([]byte{'I', 'D', '3', 3, 0, 0, byte(n >> 21 & 127), byte(n >> 14 & 127), byte(n >> 7 & 127), byte(n & 127)}, frames.Bytes()...)
	tr := Track{Source: "music", Path: "x.mp3", Format: "mp3", Size: int64(len(data))}
	got := embeddedRightsCandidates(tr, bytes.NewReader(data))
	if len(got) != 3 || got[2].License != "unknown" {
		t.Fatal(got)
	}
	got = append(got, licenseCandidate{License: "CC0-1.0", Source: "music/x.mp3.license", Text: "SPDX-License-Identifier: CC0-1.0"})
	if _, ok := automaticRight(tr, got, nil); ok {
		t.Fatal("conflicting metadata accepted")
	}
}

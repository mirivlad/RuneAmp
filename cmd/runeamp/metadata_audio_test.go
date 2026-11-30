package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestModernAudioTags(t *testing.T) {
	if _, e := exec.LookPath("ffmpeg"); e != nil {
		t.Skip("ffmpeg unavailable")
	}
	for _, format := range []string{"mp3", "flac", "ogg", "opus", "m4a", "wav"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			name := "tone." + format
			cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-metadata", "title=Test tone", "-metadata", "artist=Test artist", "-metadata", "date=2024-01-02", "-metadata", "group=Test group", filepath.Join(dir, name))
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Fatalf("%v: %s", e, b)
			}
			r, e := os.OpenRoot(dir)
			if e != nil {
				t.Fatal(e)
			}
			defer r.Close()
			st, e := r.Stat(name)
			if e != nil {
				t.Fatal(e)
			}
			track, _ := makeTrack("music", name, st.Size())
			track = extractMetadata(track, r, name)
			if track.Title != "Test tone" || track.Author != "Test artist" || track.Year != "2024" {
				t.Fatal(track.Metadata)
			}
			if (format == "mp3" || format == "flac" || format == "ogg" || format == "opus") && track.Group != "Test group" {
				t.Fatal(track.Metadata)
			}
		})
	}
}
func TestMalformedTagBounds(t *testing.T) {
	b := []byte("ID3\x04\x00\x00\x7f\x7f\x7f\x7f")
	m := Metadata{}
	extractID3(bytes.NewReader(b), int64(len(b)), &m)
	b = []byte("fLaC\x84\xff\xff\xff")
	extractFLAC(bytes.NewReader(b), int64(len(b)), &m)
	bad := make([]byte, 12)
	binary.LittleEndian.PutUint32(bad, 0xffffffff)
	vorbisTags(bad, &m)
	if m != (Metadata{}) {
		t.Fatal(m)
	}
}
func TestExplicitLegacyEncoding(t *testing.T) {
	b := []byte{0xcf, 0xe5, 0xf1, 0xed, 0xff}
	t.Setenv("RUNEAMP_LEGACY_ENCODING", "")
	if s := legacyTag(b); s != "" {
		t.Fatal(s)
	}
	t.Setenv("RUNEAMP_LEGACY_ENCODING", "cp1251")
	if s := legacyTag(b); s != "Песня" {
		t.Fatal(s)
	}
	t.Setenv("RUNEAMP_LEGACY_ENCODING", "cp866")
	if s := legacyTag([]byte{0x8f, 0xa5, 0xe1, 0xad, 0xef}); s != "Песня" {
		t.Fatal(s)
	}
}
func TestGD3AndVTX(t *testing.T) {
	b := make([]byte, 0x40)
	copy(b, "Vgm ")
	binary.LittleEndian.PutUint32(b[20:24], 0x40-20)
	var tags bytes.Buffer
	for _, s := range []string{"Song", "", "Game", "", "System", "", "Author", "", "1995/01/01", "", ""} {
		for _, c := range s {
			binary.Write(&tags, binary.LittleEndian, uint16(c))
		}
		binary.Write(&tags, binary.LittleEndian, uint16(0))
	}
	b = append(b, []byte("Gd3 ")...)
	b = binary.LittleEndian.AppendUint32(b, 0x100)
	b = binary.LittleEndian.AppendUint32(b, uint32(tags.Len()))
	b = append(b, tags.Bytes()...)
	m := Metadata{}
	extractVGM(bytes.NewReader(b), int64(len(b)), &m)
	if m.Title != "Song" || m.Author != "Author" || m.Platform != "System" || m.Year != "1995" {
		t.Fatal(m)
	}
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, e := gz.Write(b); e != nil {
		t.Fatal(e)
	}
	if e := gz.Close(); e != nil {
		t.Fatal(e)
	}
	var got Metadata
	extractVGZ(&compressed, &got)
	if got != m {
		t.Fatal(got)
	}

	b = make([]byte, 16)
	copy(b, "ay")
	binary.LittleEndian.PutUint16(b[10:12], 1998)
	b = append(b, []byte("Title\x00Author\x00From\x00Tracker\x00Comment\x00")...)
	m = Metadata{}
	extractRegisters(bytes.NewReader(b), int64(len(b)), "vtx", &m)
	if m.Title != "Title" || m.Author != "Author" || m.Year != "1998" || m.Chip != "AY-3-8910" {
		t.Fatal(m)
	}
}

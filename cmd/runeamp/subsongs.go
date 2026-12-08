package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// One-based song numbers in the API, independent of a decoder's indexing.
func songHeader(t *Track, b []byte) {
	n, start := 0, 0
	switch t.Format {
	case "sid":
		t.SIDSeconds = sidSeconds()
		if len(b) < 118 || (string(b[:4]) != "PSID" && string(b[:4]) != "RSID") {
			return
		}
		version, off := binary.BigEndian.Uint16(b[4:]), int(binary.BigEndian.Uint16(b[6:]))
		if version < 1 || version > 4 || off < 118 || (version >= 2 && off < 124) || int64(off) >= t.Size || t.Size > 65536+126 {
			return
		}
		n, start = int(binary.BigEndian.Uint16(b[14:])), int(binary.BigEndian.Uint16(b[16:]))
		t.Title = legacyTag(b[22:54])
		t.Author = legacyTag(b[54:86])
		t.Platform = "Commodore 64"
		t.Chip = "SID"
		if version >= 2 && len(b) >= 120 {
			switch (binary.BigEndian.Uint16(b[118:]) >> 4) & 3 {
			case 1:
				t.Chip = "MOS 6581"
			case 2:
				t.Chip = "MOS 8580"
			}
		}
	case "ay":
		if len(b) < 20 || string(b[:8]) != "ZXAYEMUL" {
			return
		}
		n, start = int(b[16])+1, int(b[17])+1
	case "nsf":
		if len(b) < 128 || string(b[:5]) != "NESM\x1a" {
			return
		}
		n, start = int(b[6]), int(b[7])
	case "gbs":
		if len(b) < 112 || string(b[:3]) != "GBS" || b[3] != 1 {
			return
		}
		n, start = int(b[4]), int(b[5])
	}
	if n < 1 || n > 256 || start < 1 || start > n {
		return
	}
	t.Songs = n
	t.DefaultSong = start
	t.Song = start
}
func extractSongs(t Track, f *os.File) Track {
	b := make([]byte, 128)
	n, _ := f.ReadAt(b, 0)
	songHeader(&t, b[:n])
	return t
}
func songNumber(t Track) int {
	if t.Song > 0 {
		return t.Song
	}
	return 1
}

// A selected subsong is a virtual reference, never a second physical track.
// It follows the stable base ID through moves and disappears with the file.
func splitSongID(id string) (string, int, bool) {
	base, suffix, found := strings.Cut(id, "~")
	if len(base) != 32 {
		return "", 0, false
	}
	if !found {
		return base, 0, true
	}
	n, e := strconv.Atoi(suffix)
	if e != nil || n < 1 || n > 256 || strconv.Itoa(n) != suffix {
		return "", 0, false
	}
	return base, n, true
}
func validTrackID(id string) bool { _, _, ok := splitSongID(id); return ok }
func (a *App) lookupTrackLocked(id string) (Track, bool) {
	if t, ok := a.tracks[id]; ok {
		return t, true
	}
	base, n, ok := splitSongID(id)
	if !ok || n == 0 {
		return Track{}, false
	}
	t, ok := a.tracks[base]
	if !ok || n > t.Songs {
		return Track{}, false
	}
	t.ID = id
	t.Song = n
	t.Name = fmt.Sprintf("%s · %d/%d", t.Name, n, t.Songs)
	return t, true
}
func (a *App) validatedSong(t Track, f *os.File) (int, error) {
	if t.Mode != "sid" && t.Mode != "gme" {
		return 1, nil
	}
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	actual := extractSongs(Track{Format: t.Format, Size: st.Size()}, f)
	if actual.Songs == 0 {
		if t.Format == "sid" || strings.Contains(t.ID, "~") {
			return 0, io.ErrUnexpectedEOF
		}
		return 1, nil
	}
	if !strings.Contains(t.ID, "~") {
		return actual.DefaultSong, nil
	}
	if n := songNumber(t); n <= actual.Songs {
		return n, nil
	}
	return 0, io.ErrUnexpectedEOF
}

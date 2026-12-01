package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestTrackerCompilerTags(t *testing.T) {
	for _, shift := range []int{0, 1} {
		b := make([]byte, 512)
		b[0] = 6
		b[7+shift] = 1
		off := 9 + shift
		binary.LittleEndian.PutUint16(b[1+shift:], uint16(off+63))
		binary.LittleEndian.PutUint16(b[3+shift:], 200)
		binary.LittleEndian.PutUint16(b[5+shift:], 300)
		copy(b[off:], []byte("ASM COMPILATION OF "))
		copy(b[off+19:], []byte("Test title          "))
		copy(b[off+39:], []byte(" BY "))
		copy(b[off+43:], []byte("Test author         "))
		var m Metadata
		ext := "asc"
		if shift == 0 {
			ext = "as0"
		}
		extractASC(bytes.NewReader(b), int64(len(b)), ext, &m)
		if m.Title != "Test title" || m.Author != "Test author" {
			t.Fatal(ext, m)
		}
		b[off+39] = '?'
		m = Metadata{}
		extractASC(bytes.NewReader(b), int64(len(b)), ext, &m)
		if m.Title != "" || m.Author != "" {
			t.Fatal("invalid marker", m)
		}
	}
	b := make([]byte, 512)
	b[0] = 5
	for i := 1; i < 9; i += 2 {
		binary.LittleEndian.PutUint16(b[i:], uint16(100+i*2))
	}
	copy(b[10:], "KSA SOFTWARE COMPILATION OF ")
	copy(b[38:], "Example by someone       ")
	var m Metadata
	extractSTP(bytes.NewReader(b), int64(len(b)), &m)
	if m.Title != "Example by someone" || m.Author != "" {
		t.Fatal(m)
	}
	b[1] = 0
	b[2] = 0
	m = Metadata{}
	extractSTP(bytes.NewReader(b), int64(len(b)), &m)
	if m.Title != "" {
		t.Fatal("invalid pointer", m)
	}
}
func TestMODHeaders(t *testing.T) {
	b := make([]byte, 600+1024+64)
	copy(b, "Old Soundtracker")
	b[470] = 1
	b[45] = 64
	binary.BigEndian.PutUint16(b[42:], 32)
	var m Metadata
	extractMOD(bytes.NewReader(b), int64(len(b)), &m)
	if m.Title != "Old Soundtracker" {
		t.Fatal(m)
	}
	m = Metadata{}
	extractMOD(bytes.NewReader(b[:600]), 600, &m)
	if m.Title != "" {
		t.Fatal("truncated", m)
	}
	b = make([]byte, 2048)
	copy(b, "Rare 12 channels")
	copy(b[1080:], "12CH")
	m = Metadata{}
	extractMOD(bytes.NewReader(b), int64(len(b)), &m)
	if m.Title != "Rare 12 channels" {
		t.Fatal(m)
	}
}

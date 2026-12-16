package main

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

func TestArchiveReleaseDocuments(t *testing.T) {
	for _, format := range []string{"zip", "tar"} {
		t.Run(format, func(t *testing.T) {
			if format == "tar" {
				needReader(t)
			}
			a := setup(t)
			a.musicWritable = true
			docs := []zipEntry{
				{"Album/song.pt3", []byte("test module"), 0},
				{"Album/song.pt3.license", []byte("SPDX-License-Identifier: CC0-1.0"), 0},
				{"Album/INTRO.NFO", []byte("This work is CC0-1.0"), 0},
				{"Album/README.txt", []byte("Read this release"), 0},
				{"Album/oversize.nfo", bytes.Repeat([]byte("x"), maxReleaseDocument+1), 0},
				{"Album/tool.sh", []byte("#!/bin/sh"), 0},
				{"Album/empty.txt", nil, 0},
				{"../outside.nfo", []byte("CC0-1.0"), 0},
			}
			var data []byte
			if format == "zip" {
				data = zipData(t, docs...)
			} else {
				var b bytes.Buffer
				w := tar.NewWriter(&b)
				for _, d := range docs {
					if e := w.WriteHeader(&tar.Header{Name: d.name, Mode: 0644, Size: int64(len(d.data)), Typeflag: tar.TypeReg}); e != nil {
						t.Fatal(e)
					}
					if _, e := w.Write(d.data); e != nil {
						t.Fatal(e)
					}
				}
				if e := w.Close(); e != nil {
					t.Fatal(e)
				}
				data = b.Bytes()
			}
			w := zipRequest(t, a, ".", "Release."+format, data)
			var report zipReport
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &report) != nil || report.Tracks != 1 || report.Documents != 3 || report.Skipped != 4 {
				t.Fatal(w.Code, w.Body.String())
			}
			root := a.roots["music"]
			for _, name := range []string{"song.pt3.license", "INTRO.NFO", "README.txt"} {
				if _, e := root.ReadFile("Release/Album/" + releaseDocumentDir + "/" + name); e != nil {
					t.Fatal(name, e)
				}
			}
			for _, name := range []string{"song.pt3.license", "tool.sh", releaseDocumentDir + "/oversize.nfo", releaseDocumentDir + "/empty.txt"} {
				if _, e := root.Lstat("Release/Album/" + name); !os.IsNotExist(e) {
					t.Fatal("unexpected", name, e)
				}
			}
			if len(a.tracks) != 1 {
				t.Fatal(len(a.tracks))
			}
		})
	}
}

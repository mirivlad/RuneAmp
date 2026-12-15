package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path"
	"strings"
)

const sceneIndexURL = "https://archive.scene.org/ls-lR.gz"

func sceneCatalogJSONL(ctx context.Context, r io.Reader) ([]byte, error) {
	br := bufio.NewReader(r)
	if magic, e := br.Peek(2); e == nil && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, e := gzip.NewReader(br)
		if e != nil {
			return nil, e
		}
		defer gz.Close()
		r = gz
	} else {
		r = br
	}
	limited := &io.LimitedReader{R: r, N: rightsCatalogMaxPlain + 1}
	scan := bufio.NewScanner(limited)
	scan.Buffer(make([]byte, 64<<10), 256<<10)
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	dir := ""
	root := false
	count := 0
	for scan.Scan() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		line := strings.TrimSuffix(scan.Text(), "\r")
		if strings.HasSuffix(line, ":") && !strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "d") && !strings.HasPrefix(line, "l") {
			p := strings.TrimSuffix(line, ":")
			if p == "pub" {
				root = true
				dir = "/"
			} else if strings.HasPrefix(p, "pub/") && validArchivePath(p) {
				dir = "/" + strings.TrimPrefix(p, "pub/")
			} else {
				dir = ""
			}
			continue
		}
		if dir == "" || !strings.HasPrefix(line, "-") {
			continue
		}
		// GNU ls -l: mode links owner group size month day time/year filename.
		// Keep the entire filename, including spaces, rather than Fields()[8].
		rest := line
		ok := true
		for i := 0; i < 8; i++ {
			rest = strings.TrimLeft(rest, " \t")
			j := strings.IndexAny(rest, " \t")
			if j < 0 {
				ok = false
				break
			}
			rest = rest[j:]
		}
		if !ok {
			continue
		}
		file := strings.TrimLeft(rest, " \t")
		if file == "" || len(file) > 512 || strings.ContainsAny(file, "/\\\x00") {
			continue
		}
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(file), "."))
		family := formatInfo(ext).Family
		if family != "tracker" && family != "chiptune" {
			continue
		}
		p := path.Join(dir, file)
		if !safeScenePath(p) {
			continue
		}
		v := rightsCatalogRecord{Filename: file, Title: strings.TrimSuffix(file, path.Ext(file)), Format: ext, Path: p, URL: sceneViewURL(p), Evidence: "Scene.org: " + p}
		if !catalogRecordValid(v) {
			continue
		}
		if e := enc.Encode(v); e != nil {
			return nil, e
		}
		count++
		if count%512 == 0 {
			catalogParsed(ctx, count)
		}
		if count > rightsCatalogMaxRows || out.Len() > rightsCatalogMaxPlain {
			return nil, errors.New("Scene.org: слишком большой индекс")
		}
	}
	if e := scan.Err(); e != nil {
		return nil, e
	}
	if limited.N <= 0 {
		return nil, errors.New("Scene.org: превышен лимит распакованного индекса")
	}
	if !root || count == 0 {
		return nil, errors.New("ожидается полный список Scene.org ls-lR")
	}
	return out.Bytes(), nil
}

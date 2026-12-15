package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func demoFixture(t *testing.T, sql string) []byte {
	t.Helper()
	var b bytes.Buffer
	g := gzip.NewWriter(&b)
	if _, e := g.Write([]byte(sql)); e != nil {
		t.Fatal(e)
	}
	if e := g.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}

const demoSQLFixture = `-- PostgreSQL database dump
COPY public.demoscene_nick (id, releaser_id, name) FROM stdin;
1	100	Test Author
2	200	Other Author
\.
COPY public.demoscene_releaserexternallink (link_class, parameter, releaser_id) FROM stdin;
BaseUrl	https://example.test/music	100
\.
COPY public.productions_credit (production_id, nick_id, category) FROM stdin;
10	1	Music
\.
COPY public.productions_production (id, title, supertype) FROM stdin;
10	Example Tune	music
20	Example Demo	production
\.
COPY public.productions_production_author_nicks (production_id, nick_id) FROM stdin;
10	1
20	2
\.
COPY public.productions_productionlink (link_class, parameter, production_id) FROM stdin;
SceneOrgFile	/music/test/example.mod	10
CsdbMusic	123	10
AmpModule	456	10
SceneOrgFile	/demos/test/demo.zip	20
\.
-- PostgreSQL database dump complete
`

func TestNativeDemozooDump(t *testing.T) {
	a := providerApp(t)
	ctx := context.Background()
	raw := demoFixture(t, demoSQLFixture)
	n, e := a.importRightsCatalog(ctx, "demozoo", "demozoo-sql-gz", raw)
	if e != nil || n != 1 {
		t.Fatal(n, e)
	}
	var evidence string
	if e = a.db.QueryRow("SELECT evidence FROM rights_catalog WHERE provider=(SELECT storage FROM rights_catalog_active WHERE provider='demozoo')").Scan(&evidence); e != nil {
		t.Fatal(e)
	}
	for _, v := range []string{"https://files.scene.org/view/music/test/example.mod", "https://csdb.dk/sid/?id=123", "https://amp.dascene.net/module/456", "https://example.test/music"} {
		if !strings.Contains(evidence, v) {
			t.Fatal(v, evidence)
		}
	}
	h := a.catalogRightsLookup("demozoo", rightsLookup{Track: Track{Format: "mod", Path: "example.mod", Name: "example.mod"}})
	if len(h) == 0 || h[0].Status != "identity" {
		t.Fatal(h)
	}
	if _, ok := automaticRight(Track{}, nil, h); ok {
		t.Fatal("identity became grant")
	}
	if _, e = a.importRightsCatalog(ctx, "demozoo", "demozoo-sql-gz", demoFixture(t, strings.ReplaceAll(demoSQLFixture, "-- PostgreSQL database dump complete", ""))); e == nil {
		t.Fatal("accepted incomplete dump")
	}
	var count int
	if e = a.db.QueryRow("SELECT count FROM rights_catalog_state WHERE provider='demozoo'").Scan(&count); e != nil || count != 1 {
		t.Fatal(count, e)
	}
}
func TestNativeSceneIndex(t *testing.T) {
	a := providerApp(t)
	raw := []byte("pub:\ntotal 1\npub/music/artist:\ntotal 10\n-rw-rw-r-- 1 ftp ftpadmins 123 Dec 15 2026 song with spaces.mod\n-rw-rw-r-- 1 ftp ftpadmins 45 Jan 1 12:00 other.sid\n-rw-rw-r-- 1 ftp ftpadmins 12 Jan 1 12:00 song.mp3\nlrwxrwxrwx 1 ftp ftpadmins 12 Jan 1 12:00 bad.mod -> ../bad\n")
	n, e := a.importRightsCatalog(context.Background(), "scene", "scene-list", demoFixture(t, string(raw)))
	if e != nil || n != 2 {
		t.Fatal(n, e)
	}
	h := a.catalogRightsLookup("scene", rightsLookup{Track: Track{Format: "mod", Name: "song with spaces.mod", Path: "song with spaces.mod"}})
	if len(h) != 1 || !strings.Contains(h[0].Source, "song%20with%20spaces.mod") {
		t.Fatal(h)
	}
}
func TestNativeDemozooRealSnapshot(t *testing.T) {
	path := os.Getenv("RUNEAMP_TEST_DEMOZOO_SNAPSHOT")
	if path == "" {
		t.Skip("optional live catalog")
	}
	f, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	start := time.Now()
	data, e := demozooCatalogJSONL(context.Background(), f)
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("converted %d bytes in %s", len(data), time.Since(start))
	a := providerApp(t)
	start = time.Now()
	n, e := a.importRightsCatalog(context.Background(), "demozoo", "jsonl", data)
	if e != nil || n < 100000 {
		t.Fatal(n, e)
	}
	t.Logf("imported %d records in %s", n, time.Since(start))
}

func TestNativeBotBJSON(t *testing.T) {
	a := providerApp(t)
	raw := []byte(`[{"id":"12345","title":"example.nsf","authors_display":"Artist","format_token":"nsf","profile_url":"https://battleofthebits.com/arena/Entry/example/12345/"},{"id":"12346","title":"ignore","authors_display":"Artist","format_token":"mod","profile_url":"https://other.example/arena/Entry/example/12346/"}]`)
	n, e := a.importRightsCatalog(context.Background(), "botb-index", "botb-json", raw)
	if e != nil || n != 1 {
		t.Fatal(n, e)
	}
	h := a.catalogRightsLookup("botb-index", rightsLookup{Track: Track{Format: "nsf", Name: "example.nsf", Path: "example.nsf"}})
	if len(h) != 1 || h[0].Status != "identity" || h[0].License != "" || h[0].Exact {
		t.Fatal(h)
	}
}
func TestNativeOfficialSnapshots(t *testing.T) {
	for _, v := range []struct {
		id, kind, env string
		minimum       int
	}{
		{"scene", "scene-list", "RUNEAMP_TEST_SCENE_SNAPSHOT", 1000},
		{"hvsc", "stil", "RUNEAMP_TEST_STIL_SNAPSHOT", 1000},
		{"sndh", "sndh-zip", "RUNEAMP_TEST_SNDH_SNAPSHOT", 5000},
	} {
		t.Run(v.id, func(t *testing.T) {
			file := os.Getenv(v.env)
			if file == "" {
				t.Skip("optional live catalog")
			}
			raw, e := os.ReadFile(file)
			if e != nil {
				t.Fatal(e)
			}
			a := providerApp(t)
			start := time.Now()
			n, e := a.importRightsCatalog(context.Background(), v.id, v.kind, raw)
			if e != nil || n < v.minimum {
				t.Fatal(n, e)
			}
			t.Logf("%s: imported %d records in %s", v.id, n, time.Since(start))
		})
	}
}

func TestSNDHLatestArchive(t *testing.T) {
	raw := []byte(`<a href="files/sndh2025_lf.zip">old</a><a href="files/sndh2026_update_lf.zip">update</a><a href="https://evil.example/files/sndh2099_lf.zip">untrusted</a><a href="files/sndh2026_lf.zip">full</a>`)
	if got := latestSNDHZIP(raw); got != "https://sndh.atari.org/files/sndh2026_lf.zip" {
		t.Fatal(got)
	}
}

package main

import "net/http"

func (a *App) trackInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	t, f, e := a.get(r.PathValue("id"))
	if e != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if !a.mayServe(r, t, f) {
		http.NotFound(w, r)
		return
	}
	base, _, ok := splitSongID(t.ID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	meta := []Track{t}
	meta[0].ID = base
	if e = a.applyMetadata(meta); e != nil {
		fail(w, 500, "Ошибка метаданных")
		return
	}
	respond(w, struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Metadata
		Format string `json:"format"`
		Size   int64  `json:"size"`
		Songs  int    `json:"songs,omitempty"`
		Song   int    `json:"song,omitempty"`
	}{t.ID, t.Name, meta[0].Metadata, t.Format, t.Size, t.Songs, t.Song})
}

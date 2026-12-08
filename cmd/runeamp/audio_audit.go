package main

import (
	"context"
	"encoding/binary"
	"math"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// A short, read-only server-side decode for formats that do not use the
// client AY/openmpt workers. Share the existing transcoder concurrency limit.
func (a *App) checkAudio(w http.ResponseWriter, r *http.Request) {
	t, f, err := a.get(r.PathValue("id"))
	if err != nil {
		fail(w, 404, "Файл недоступен")
		return
	}
	defer f.Close()
	if t.Mode == "ay" {
		fail(w, 400, "Проверяется браузерным AY-декодером")
		return
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		fail(w, 503, "Все декодеры заняты")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	song, err := a.validatedSong(t, f)
	if err != nil {
		fail(w, 422, "Некорректный подтрек")
		return
	}
	args := []string{"-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe", "-threads", "1"}
	switch t.Mode {
	case "gme":
		args = append(args, "-f", "libgme", "-track_index", strconv.Itoa(song-1))
	case "module":
		args = append(args, "-f", "libopenmpt")
	}
	args = append(args, "-i", "/proc/self/fd/3", "-map", "0:a:0", "-vn", "-t", "3", "-ac", "2", "-ar", "22050", "-f", "s16le", "pipe:1")
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	cmd.ExtraFiles = []*os.File{f}
	sampleRate := 22050
	if t.Mode == "sid" {
		cmd = sidCommand(ctx, f, song, 3)
		sampleRate = 44100
	}
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			fail(w, 408, "Превышено время проверки")
			return
		}
		if ee, ok := err.(*exec.ExitError); ok {
			detail := strings.TrimSpace(string(ee.Stderr))
			if len(detail) > 320 {
				detail = detail[:320]
			}
			if detail != "" {
				fail(w, 422, "FFmpeg: "+detail)
				return
			}
		}
		fail(w, 422, "FFmpeg не смог декодировать файл")
		return
	}
	if len(out) == 0 || len(out)%4 != 0 {
		fail(w, 422, "Декодер не вернул PCM")
		return
	}
	energy := 0.0
	for i := 0; i < len(out); i += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(out[i:]))) / 32768
		energy += v * v
	}
	respond(w, map[string]float64{"seconds": float64(len(out)) / 4 / float64(sampleRate), "rms": math.Sqrt(energy / float64(len(out)/2))})
}

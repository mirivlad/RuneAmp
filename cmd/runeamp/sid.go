package main

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
)

func sidSeconds() int {
	n, e := strconv.Atoi(env("RUNEAMP_SID_SECONDS", "180"))
	if e != nil || n < 1 || n > 1800 {
		return 180
	}
	return n
}
func sidCommand(ctx context.Context, f *os.File, song, seconds int) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "runeamp-sid", strconv.Itoa(song), strconv.Itoa(seconds))
	cmd.Stdin = io.NewSectionReader(f, 0, 65536+127)
	return cmd
}
func streamSID(ctx context.Context, w http.ResponseWriter, f *os.File, song int) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	renderer := sidCommand(ctx, f, song, sidSeconds())
	pcm, e := renderer.StdoutPipe()
	if e != nil {
		fail(w, 503, "SID-декодер недоступен")
		return
	}
	if e = renderer.Start(); e != nil {
		fail(w, 503, "SID-декодер недоступен")
		return
	}
	defer func() { cancel(); _ = renderer.Wait() }()
	reader := bufio.NewReader(pcm)
	if _, e = reader.Peek(4); e != nil {
		fail(w, 422, "Не удалось декодировать SID (возможно, требуются ROM C64)")
		return
	}
	ff := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe", "-f", "s16le", "-ar", "44100", "-ac", "2", "-i", "pipe:0", "-c:a", "libmp3lame", "-b:a", "192k", "-f", "mp3", "pipe:1")
	ff.Stdin = reader
	out, e := ff.StdoutPipe()
	if e != nil {
		fail(w, 503, "FFmpeg недоступен")
		return
	}
	if e = ff.Start(); e != nil {
		fail(w, 503, "FFmpeg недоступен")
		return
	}
	defer func() { cancel(); _ = ff.Wait() }()
	b := make([]byte, 8192)
	n, e := out.Read(b)
	if n == 0 {
		fail(w, 422, "Не удалось получить аудио SID")
		return
	}
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write(b[:n]); err == nil && e == nil {
		_, _ = io.Copy(w, out)
	}
}

package main

import (
	"context"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// A bounded probe avoids trusting the file extension or deriving a duration
// from MP3 byte counts. Unknown durations retain the existing safety limit.
func gmeDurationLimit(raw string) string {
	seconds, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 {
		return "1800"
	}
	return strconv.FormatFloat(math.Min(seconds, 1800), 'f', 6, 64)
}

func gmeStreamLimit(ctx context.Context, f *os.File, index int) string {
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, "ffprobe", "-v", "error", "-protocol_whitelist", "file,pipe", "-f", "libgme", "-track_index", strconv.Itoa(index), "-i", "/proc/self/fd/3", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1")
	cmd.ExtraFiles = []*os.File{f}
	out, err := cmd.Output()
	if err != nil {
		return "1800"
	}
	return gmeDurationLimit(string(out))
}

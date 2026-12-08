package main

import (
	"net/http"
	"sort"
)

type FormatInfo struct {
	Format   string `json:"format"`
	Mode     string `json:"mode"`
	Family   string `json:"family"`
	Platform string `json:"platform,omitempty"`
	Chip     string `json:"chip,omitempty"`
}

// One registry is the source of supported extensions and their descriptors.
// Platform/chip are defaults for station grouping, not authoritative metadata.
// Portable formats do not get an invented platform.
var formatRegistry = func() map[string]FormatInfo {
	out := map[string]FormatInfo{}
	add := func(mode, family, platform, chip string, extensions ...string) {
		for _, ext := range extensions {
			out[ext] = FormatInfo{Format: ext, Mode: mode, Family: family, Platform: platform, Chip: chip}
		}
	}
	add("native", "audio", "", "", "mp3", "flac", "wav", "ogg", "opus", "m4a")
	add("convert", "audio", "", "", "aac", "aiff", "wma")
	add("ay", "chiptune", "ZX Spectrum", "AY/YM", "pt1", "pt2", "pt3", "stp", "asc", "as0", "psc", "sqt", "stc")
	add("ay", "chiptune", "ZX Spectrum", "TurboSound", "ts")
	add("ay", "chiptune", "Atari ST", "YM2149", "ym")
	add("ay", "chiptune", "", "AY/YM", "psg", "vtx")
	add("module", "tracker", "", "", "mod", "xm", "s3m", "it", "mptm", "med", "stm", "mtm", "669", "ult", "far", "m15", "nst", "stk")
	add("gme", "chiptune", "ZX Spectrum", "AY/YM", "ay")
	add("gme", "chiptune", "NES", "NES APU", "nsf")
	add("gme", "chiptune", "Super Nintendo", "SPC700", "spc")
	add("gme", "chiptune", "Game Boy", "Game Boy APU", "gbs")
	add("gme", "chiptune", "", "", "vgm", "vgz")
	add("sid", "chiptune", "Commodore 64", "SID", "sid")
	return out
}()
var formats = func() map[string]string {
	out := make(map[string]string, len(formatRegistry))
	for ext, info := range formatRegistry {
		out[ext] = info.Mode
	}
	return out
}()

func formatInfo(ext string) FormatInfo { return formatRegistry[ext] }
func knownFamily(family string) bool {
	if family == "" {
		return true
	}
	for _, f := range formatRegistry {
		if f.Family == family {
			return true
		}
	}
	return false
}
func formatCatalog(w http.ResponseWriter, r *http.Request) {
	out := make([]FormatInfo, 0, len(formats))
	for ext := range formats {
		out = append(out, formatInfo(ext))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Format < out[j].Format })
	respond(w, out)
}

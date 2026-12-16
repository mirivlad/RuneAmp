package main

// musicAccessAllowed is the common decision rule for the simplified access
// model. Each level can only restrict its parent. Inherited rules add no
// restriction; private, registered and public are ordered audiences.
// This helper does not migrate or alter existing access on its own.
func musicAccessAllowed(role string, levels ...string) bool {
	if role == "admin" {
		return true
	}
	if len(levels) == 0 || levels[0] == "inherit" {
		return false
	}
	required := 2
	for _, level := range levels {
		var allowed int
		switch level {
		case "inherit":
			continue
		case "private":
			allowed = 0
		case "registered":
			allowed = 1
		case "public":
			allowed = 2
		default:
			return false
		}
		if allowed < required {
			required = allowed
		}
	}
	switch role {
	case "listener":
		return required >= 1
	case "guest":
		return required >= 2
	default:
		return false
	}
}

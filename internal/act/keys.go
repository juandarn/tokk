package act

import "unicode/utf8"

// Key describes one key for Input.dispatchKeyEvent.
type Key struct {
	Key  string // DOM KeyboardEvent.key
	Code string // DOM KeyboardEvent.code
	VK   int    // Windows virtual key code
	Text string // text the key inserts; empty for non-printable keys
}

var named = map[string]Key{
	"Enter":      {"Enter", "Enter", 13, "\r"},
	"Tab":        {"Tab", "Tab", 9, ""},
	"Escape":     {"Escape", "Escape", 27, ""},
	"Backspace":  {"Backspace", "Backspace", 8, ""},
	"Delete":     {"Delete", "Delete", 46, ""},
	"ArrowUp":    {"ArrowUp", "ArrowUp", 38, ""},
	"ArrowDown":  {"ArrowDown", "ArrowDown", 40, ""},
	"ArrowLeft":  {"ArrowLeft", "ArrowLeft", 37, ""},
	"ArrowRight": {"ArrowRight", "ArrowRight", 39, ""},
	"Home":       {"Home", "Home", 36, ""},
	"End":        {"End", "End", 35, ""},
	"PageUp":     {"PageUp", "PageUp", 33, ""},
	"PageDown":   {"PageDown", "PageDown", 34, ""},
	"Space":      {" ", "Space", 32, " "},
}

// KeyNames lists the accepted key names, besides any single character.
const KeyNames = "Enter, Tab, Escape, Backspace, Delete, ArrowUp, ArrowDown, ArrowLeft, ArrowRight, Home, End, PageUp, PageDown, Space or a single character"

// LookupKey resolves a key name or a single character.
func LookupKey(name string) (Key, bool) {
	if k, ok := named[name]; ok {
		return k, true
	}
	if utf8.RuneCountInString(name) == 1 {
		return CharKey(name), true
	}
	return Key{}, false
}

// CharKey is the key event for one typed character.
func CharKey(ch string) Key {
	k := Key{Key: ch, Text: ch}
	if len(ch) == 1 {
		c := ch[0]
		switch {
		case c >= 'a' && c <= 'z':
			k.Code, k.VK = "Key"+string(c-32), int(c-32)
		case c >= 'A' && c <= 'Z':
			k.Code, k.VK = "Key"+ch, int(c)
		case c >= '0' && c <= '9':
			k.Code, k.VK = "Digit"+ch, int(c)
		case c == ' ':
			k.Code, k.VK = "Space", 32
		}
	}
	return k
}

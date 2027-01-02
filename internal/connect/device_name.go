package connect

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const DefaultDeviceName = "Connect|API"

func ValidDeviceName(raw string) bool {
	v := strings.TrimSpace(raw)
	if !utf8.ValidString(raw) || len([]rune(v)) > 64 {
		return false
	}
	for _, c := range raw {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}

func DeviceName(raw string) string {
	if !ValidDeviceName(raw) || strings.TrimSpace(raw) == "" {
		return DefaultDeviceName
	}
	return strings.TrimSpace(raw)
}

package connect

import (
	"os"
	"strings"
)

// Native capabilities are available on a fresh installation without an
// environment file. Explicit opt-outs remain available for optional resources.
func nativeDefaultEnabled(key string) bool {
	value := strings.TrimSpace(os.Getenv(key))
	return value == "" || strings.EqualFold(value, "true")
}

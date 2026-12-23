//go:build !windows

package platform

import (
	"fmt"
	"runtime"

	"github.com/ebitengine/purego"
)

// SDLSymbol is the address of the SDL function name.
func SDLSymbol(name string) (uintptr, error) {
	var lastErr error
	for _, library := range sdlLibraryNames() {
		handle, err := purego.Dlopen(library, 1)
		if err != nil {
			lastErr = err
			continue
		}
		sym, err := purego.Dlsym(handle, name)
		if err != nil {
			lastErr = err
			continue
		}
		return sym, nil
	}
	if lastErr != nil {
		return 0, lastErr
	}
	return 0, fmt.Errorf("symbol not found")
}

func sdlLibraryNames() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"./libSDL3.dylib", "libSDL3.dylib"}
	default:
		return []string{"./libSDL3.so.0", "libSDL3.so.0"}
	}
}

//go:build windows

package platform

import "syscall"

// SDLSymbol is the address of the SDL function name.
func SDLSymbol(name string) (uintptr, error) {
	handle, err := syscall.LoadLibrary("SDL3.dll")
	if err != nil {
		return 0, err
	}
	return syscall.GetProcAddress(handle, name)
}

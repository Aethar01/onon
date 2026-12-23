package platform

import "github.com/ebitengine/purego"

// LoadSDLSymbol points dst, a pointer to a func variable, at the SDL function
// name, for functions the SDL binding leaves out.
func LoadSDLSymbol(name string, dst any) error {
	sym, err := SDLSymbol(name)
	if err != nil {
		return err
	}
	purego.RegisterFunc(dst, sym)
	return nil
}

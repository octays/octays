//go:build !darwin

package selfupdate

import "os"

func lockMacBundle(string) (*os.File, error) { return nil, ErrUnsupported }

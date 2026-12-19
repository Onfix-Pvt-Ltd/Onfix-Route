//go:build unix && !linux && !darwin

package projects

import "os"

func birth(*os.File) string { return "" }

//go:build unix && !linux

package projects

import "os"

func preserveEditorACL(*os.Root, string, os.FileInfo, *os.File) error { return nil }

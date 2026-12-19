package projects

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func signedInstall() gitInstall {
	systemDir, e := windows.GetSystemDirectory()
	if e != nil {
		return gitInstall{}
	}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86} {
		programs, e := windows.KnownFolderPath(id, windows.KF_FLAG_DEFAULT_PATH)
		if e != nil {
			continue
		}
		if g := bundledGit(programs, systemDir); g.helper != "" {
			return g
		}
	}
	return gitInstall{}
}

func bundledGit(programs, systemDir string) gitInstall {
	root := filepath.Join(programs, "Git")
	git := filepath.Join(root, "cmd", "git.exe")
	if !installedExecutable(git) {
		return gitInstall{}
	}
	for _, arch := range []string{"ucrt64", "mingw64", "clangarm64", "mingw32"} {
		bin := filepath.Join(root, arch, "bin")
		helper := filepath.Join(bin, "git-credential-manager.exe")
		if installedExecutable(helper) {
			search := strings.Join([]string{filepath.Dir(git), bin, filepath.Join(root, "usr", "bin"), systemDir}, string(os.PathListSeparator))
			return gitInstall{git: git, helper: helper, searchPath: search}
		}
	}
	return gitInstall{}
}

func installedExecutable(path string) bool {
	dir, _, e := folder(filepath.Dir(path))
	if e != nil {
		return false
	}
	defer dir.Close()
	fi, e := os.Lstat(path)
	return e == nil && fi.Mode().IsRegular() && !isLink(fi)
}

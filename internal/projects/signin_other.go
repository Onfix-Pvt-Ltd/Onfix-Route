//go:build !windows

package projects

func signedInstall() gitInstall { return gitInstall{} }

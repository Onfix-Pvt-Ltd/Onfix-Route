package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: llmr-release {keygen|package|verify} [flags]")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	switch args[0] {
	case "keygen":
		privatePath := flags.String("private-key", "", "new private key file (PEM)")
		publicPath := flags.String("public-key", "", "new public key file (PEM)")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || *privatePath == "" || *publicPath == "" {
			return errors.New("keygen requires -private-key and -public-key")
		}
		if err := generateKeys(*privatePath, *publicPath); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Generated Ed25519 keypair.")
	case "package":
		source := flags.String("source", ".", "project root containing the built binaries and assets")
		out := flags.String("out", "", "new release directory")
		version := flags.String("version", "", "release version")
		privatePath := flags.String("private-key", "", "Ed25519 private key file (PEM)")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || *out == "" || *version == "" || *privatePath == "" {
			return errors.New("package requires -out, -version and -private-key")
		}
		if err := packageRelease(*source, *out, *version, *privatePath); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Packaged and signed %s.\n", *version)
	case "verify":
		dir := flags.String("dir", "", "release directory")
		publicPath := flags.String("public-key", "", "trusted external Ed25519 public key file (PEM)")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || *dir == "" || *publicPath == "" {
			return errors.New("verify requires -dir and -public-key")
		}
		version, err := verifyRelease(*dir, *publicPath)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Verified %s and all platform archives with the supplied public key.\n", version)
	default:
		return fmt.Errorf("unknown command %q (use keygen, package or verify)", args[0])
	}
	return nil
}

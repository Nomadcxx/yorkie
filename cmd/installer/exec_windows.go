package main

import (
	"errors"
	"os"
	"os/exec"
)

// execProcess stands in for exec, which Windows lacks: it runs yorkie setup
// on this console and exits with its status, so the installer ends the way
// a replaced process would. It returns only when the command cannot start.
func execProcess(argv0 string, argv, envv []string) error {
	cmd := exec.Command(argv0, argv[1:]...)
	cmd.Env = envv
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		os.Exit(exit.ExitCode())
	}
	if err != nil {
		return err
	}
	os.Exit(0)
	return nil
}

//go:build unix

package main

import "syscall"

// execProcess replaces the installer with yorkie setup.
var execProcess = syscall.Exec

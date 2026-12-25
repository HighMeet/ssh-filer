//go:build windows

package main

import "os/exec"

func rdSetPdeathsig(cmd *exec.Cmd) {}

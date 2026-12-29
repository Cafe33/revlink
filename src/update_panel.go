package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func (m *menuReader) confirmUpdate() (bool, error) {
	fmt.Println("  Update this server from github.com/Cafe33/revlink (main)")
	fmt.Println("  Managed services may restart. Active sessions may disconnect briefly.")
	answer, err := m.read("  Update now? [y/N] ")
	return err == nil && (strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes")), err
}

func updatePanel() error {
	if demo {
		return fmt.Errorf("updates disabled in demo mode")
	}
	cmd := exec.Command("bash", "-c", `set -eu
script=$(curl -q -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 10 --max-time 60 --retry 2 https://raw.githubusercontent.com/Cafe33/revlink/main/install.sh)
test -n "$script"
bash -n -c "$script"
exec bash -c "$script" revlink-update --update`)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

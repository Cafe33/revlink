package main

import (
	"errors"
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

var listenerPID = regexp.MustCompile("pid=([0-9]+)")

type portConflict struct {
	port  int
	owner string
	cause error
}

func (e *portConflict) Error() string {
	if e.owner == "" {
		return fmt.Sprintf("customer TCP port %d is occupied: %v", e.port, e.cause)
	}
	return fmt.Sprintf("customer TCP port %d is occupied by %s", e.port, e.owner)
}

func describePortConflict(port int, err error) error {
	if !errors.Is(err, syscall.EADDRINUSE) {
		return err
	}
	output, _ := exec.Command("ss", "-H", "-lntp", "sport = :"+strconv.Itoa(port)).Output()
	owner := strings.TrimSpace(string(output))
	if match := listenerPID.FindStringSubmatch(owner); len(match) == 2 {
		unit, _ := exec.Command("ps", "-p", match[1], "-o", "unit=").Output()
		if name := strings.TrimSpace(string(unit)); strings.HasSuffix(name, ".service") {
			owner = name
		}
	}
	return &portConflict{port, owner, err}
}

func checkCustomerPorts(item record) error {
	ports, err := replacementPorts(item)
	if err != nil {
		return err
	}
	for _, port := range ports {
		listener, err := net.Listen("tcp4", ":"+strconv.Itoa(port))
		if err != nil {
			return describePortConflict(port, err)
		}
		listener.Close()
	}
	return nil
}

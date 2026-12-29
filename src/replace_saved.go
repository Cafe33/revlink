package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"
)

// Probe the configured transport with its saved credentials and the remote
// benchmark target. Do not bind a customer port during this check.
func probeSavedDirect(root string) error {
	var group groupConfig
	if err := json.Unmarshal([]byte(readText(filepath.Join(root, "routes.json"))), &group); err != nil {
		return err
	}
	var failures error
	for _, entry := range group.Entries {
		if len(entry.Args) == 0 || entry.Args[0] != "direct-client" {
			continue
		}
		flags := map[string]string{}
		for i, a := range entry.Args[:len(entry.Args)-1] {
			flags[a] = entry.Args[i+1]
		}
		dir := flags["--dir"]
		token, err := loadToken(filepath.Join(dir, "token"))
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		result, err := measure(ctx, entry.Mode, flags["--connect"], flags["--sni"], readText(filepath.Join(dir, "pin.txt")), token, 0)
		cancel()
		if err == nil {
			fmt.Printf("  %s preflight OK / %.1f ms\\n", label(entry.Mode), result.RTT)
			return nil
		}
		failures = errors.Join(failures, fmt.Errorf("%s: %w", label(entry.Mode), err))
	}
	return errors.Join(errors.New("saved entry has no reachable direct member"), failures)
}

func (m *menuReader) replaceSaved(next record) error {
	if !next.Entry || next.Wire != "balance" {
		return errors.New("select a stopped Iran balancer")
	}
	nextUnit := next.Name + ".service"
	state := serviceStatus(nextUnit)
	if state != "inactive" && state != "failed" {
		return errors.New("stop this replacement entry first")
	}
	ports, err := replacementPorts(next)
	if err != nil {
		return err
	}
	slices.Sort(ports)
	all, err := records()
	if err != nil {
		return err
	}
	var matches []record
	for _, old := range all {
		if !old.Entry || old.Name == next.Name {
			continue
		}
		previous, err := replacementPorts(withCurrentPorts(old))
		if err != nil {
			continue
		}
		slices.Sort(previous)
		if slices.Equal(ports, previous) && serviceStatus(old.Name+".service") == "active" {
			matches = append(matches, old)
		}
	}
	if len(matches) != 1 {
		return errors.New("need exactly one active Iran entry with the same customer ports")
	}
	old := matches[0]
	unlock, err := testLock()
	if err != nil {
		return err
	}
	defer unlock()
	root := filepath.Join(stateRoot, next.Name)
	if err = probeSavedDirect(root); err != nil {
		return err
	}
	fmt.Printf("  Replace %s with %s / TCP %s / clients reconnect\\n", old.Name, next.Name, formatPorts(ports))
	answer, err := m.read("  Type replace to confirm > ")
	if err != nil || answer != "replace" {
		return err
	}
	oldUnit := old.Name + ".service"
	boot := readPanelRow(old).boot == "enabled"
	state = serviceStatus(nextUnit)
	if serviceStatus(oldUnit) != "active" || (state != "failed" && state != "inactive") {
		return errors.New("service state changed; open the menu again")
	}
	return swapRoute(oldUnit, boot, system, func(created *string) error {
		*created = nextUnit
		if err := checkCustomerPorts(next); err != nil {
			return err
		}
		if err := system("start", nextUnit); err != nil {
			return err
		}
		_, err := socketMeasure(filepath.Join(root, "speed.sock"), "balance", 0)
		for i := 0; err != nil && i < 4; i++ {
			time.Sleep(250 * time.Millisecond)
			_, err = socketMeasure(filepath.Join(root, "speed.sock"), "balance", 0)
		}
		if err != nil {
			return fmt.Errorf("replacement tunnel probe: %w", err)
		}
		if boot {
			return system("enable", nextUnit)
		}
		return nil
	})
}

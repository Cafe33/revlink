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

func savedDirectMember(root string, index int, mode string) (startData, error) {
	var group groupConfig
	if err := json.Unmarshal([]byte(readText(filepath.Join(root, "routes.json"))), &group); err != nil {
		return startData{}, err
	}
	if index < 0 || index >= len(group.Entries) {
		return startData{}, errors.New("member changed, refresh")
	}
	entry := group.Entries[index]
	if entry.Mode != mode || len(entry.Args) < 2 || entry.Args[0] != "direct-client" {
		return startData{}, errors.New("member changed, refresh")
	}
	return entry, nil
}

func memberFlag(entry startData, flag string) string {
	for i, arg := range entry.Args {
		if arg == flag && i+1 < len(entry.Args) {
			return entry.Args[i+1]
		}
	}
	return ""
}

func measureSavedMember(ctx context.Context, entry startData, name string, ticks byte) (sample, error) {
	dir := memberFlag(entry, "--dir")
	token, err := loadToken(filepath.Join(dir, "token"))
	if err != nil {
		return sample{}, err
	}
	return measure(ctx, entry.Mode, memberFlag(entry, "--connect"), name, readText(filepath.Join(dir, "pin.txt")), token, ticks)
}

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
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		result, err := measureSavedMember(ctx, entry, memberFlag(entry, "--sni"), 0)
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

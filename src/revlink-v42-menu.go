package main

import (
	"bufio"
	"net"

	"crypto/rand"

	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const stateRoot = "/etc/revlink-v42"
const unitRoot = "/etc/systemd/system"

var unitID = regexp.MustCompile("^revlink-v42-(portal|bridge)-[a-f0-9]{12}$")

type menuReader struct {
	profile  string
	input    *bufio.Scanner
	eof      bool
	finished bool
}
type record struct {
	Reverse        bool
	Wire, Hostname string
	Entry          bool
	Kind           string
	Transport      string
	Name           string
	Role           string
	Endpoint       string
}

func (m *menuReader) read(prompt string) (string, error) {
	fmt.Print(prompt)
	if !m.input.Scan() {
		m.eof = true
		if err := m.input.Err(); err != nil {
			return "", err
		}
		return "", io.EOF
	}
	return strings.TrimSpace(m.input.Text()), nil
}
func (m *menuReader) choice(title string, items ...string) (int, error) {
	menuTitle(title, items)
	for {
		input, err := m.read("> ")
		if err != nil {
			return 0, err
		}
		if input == "" {
			continue
		}
		number, err := strconv.Atoi(input)
		if err == nil && number >= 1 && number <= len(items) {
			return number, nil
		}
		fmt.Println("Enter one of the listed numbers.")
	}
}
func validPort(n int) bool     { return n >= 1 && n <= 65535 }
func validLinkPort(n int) bool { return n >= 10000 && validPort(n) }
func (m *menuReader) linkPort(prompt string, fallback int) (int, error) {
	for {
		s, err := m.read(prompt)
		if err != nil {
			return 0, err
		}
		if s == "" && fallback != 0 {
			return fallback, nil
		}
		n, err := strconv.Atoi(s)
		if err == nil && validLinkPort(n) {
			return n, nil
		}
		fmt.Println("Enter a five-digit tunnel TCP port from 10000 through 65535.")
	}
}

func runMenu() error {
	if os.Geteuid() != 0 {
		return errors.New("run the menu as root (sudo revlink menu)")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return errors.New("systemd is required for the management menu")
	}
	if err := os.MkdirAll(stateRoot, 0700); err != nil {
		return err
	}
	m := &menuReader{input: bufio.NewScanner(os.Stdin)}
	if os.Getenv("REVLINK_CLASSIC") == "1" {
		return classicMenu(m)
	}
	return m.dashboard()
}
func classicMenu(m *menuReader) error {
	for {
		action, err := m.choice("RevLink v4.5.42 | Tunnel Manager", "New tunnel", "Pairing information", "Tunnel status", "Speed test", "Remove tunnel", "Remove all managed tunnels", "Exit", "ICMP diagnostics (IPv4)", "Toggle local ping ["+pingStatus(pingFile)+"]", "Live health")
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		switch action {
		case 1:
			role, e := m.choice("This server", "Kharej - generate code", "Iran - paste code", "Back")
			if e != nil {
				return e
			}
			if role == 1 {
				err = m.createUnified()
			} else if role == 2 {
				err = m.joinAgent()
			}
		case 2:
			err = m.pending()
		case 3:
			_, err = showRecords()
		case 4:
			err = m.speed()
		case 5:
			err = m.removeOne()
		case 6:
			choice, e := m.choice("Remove ALL managed v4.2 through v4.5 tunnels on this server?", "Remove all", "Cancel")
			if e != nil {
				err = e
				break
			}
			if choice == 1 {
				items, e := records()
				if e != nil {
					err = e
					break
				}
				for _, item := range items {
					if e := removeUnit(item.Name); e != nil {
						err = errors.Join(err, e)
					}
				}
			}
		case 10:
			err = m.liveHealth()
			if err == nil {
				continue
			}
		case 9:
			err = togglePing(pingFile)
		case 8:
			ip, e := m.read("Peer IPv4: ")
			if e != nil {
				return e
			}
			a := net.ParseIP(strings.TrimSpace(ip))
			if a.To4() == nil || !a.IsGlobalUnicast() {
				err = errors.New("enter a peer IPv4 unicast address")
			} else {
				fmt.Println(icmpReport(a.String()))
			}
		case 7:
			return nil
		}
		if m.finished {
			m.finished = false
			continue
		}
		if m.eof {
			return nil
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
		}
		if tty {
			if _, e := m.read("\n  " + aqua("Enter") + " to return to dashboard  "); e != nil {
				return nil
			}
		}
	}
}

func newRecord(role, endpoint string) (record, error) {
	var r [6]byte
	if _, err := rand.Read(r[:]); err != nil {
		return record{}, err
	}
	return record{Name: "revlink-v42-" + role + "-" + hex.EncodeToString(r[:]), Role: role, Endpoint: endpoint}, nil
}

func system(args ...string) error {
	cmd := exec.Command("systemctl", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func installUnit(item record, args []string) error {
	if !unitID.MatchString(item.Name) {
		return errors.New("invalid unit name")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if !regexp.MustCompile("^/[a-zA-Z0-9/_.,+-]+$").MatchString(exe) {
		return errors.New("install the executable at /opt/revlink-v42/revlink first")
	}
	if item.Entry {
		if err := checkCustomerPorts(item); err != nil {
			return err
		}
	}
	name := item.Name + ".service"
	path := filepath.Join(unitRoot, name)
	encoded, err := json.Marshal(item)
	if err != nil {
		return err
	}
	body := "[Unit]\nDescription=RevLink v4.5.42 tunnel\nAfter=network-online.target\nWants=network-online.target\n" +
		"[Service]\nType=exec\nNoNewPrivileges=true\nRestart=on-failure\nRestartSec=2\nRestartPreventExitStatus=98\n" +
		"ExecStart=" + exe + " " + strings.Join(args, " ") + "\n[Install]\nWantedBy=multi-user.target\n"
	if len(args) > 0 && (item.Role == "portal" && args[0] == "agent" || item.Role == "bridge" && item.Entry) {
		body = strings.Replace(body, "\n[Install]", "\nExecStopPost="+exe+" firewall-clean "+item.Name+"\n[Install]", 1)
	}
	fd, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		removeCreatedFiles(item.Name)
		return err
	}
	_, writeErr := fd.WriteString(body)
	closeErr := fd.Close()
	if err = errors.Join(writeErr, closeErr); err != nil {
		os.Remove(path)
		removeCreatedFiles(item.Name)
		return err
	}
	if err = os.WriteFile(filepath.Join(stateRoot, item.Name, "meta.json"), encoded, 0600); err != nil {
		os.Remove(path)
		removeCreatedFiles(item.Name)
		return err
	}
	if err = system("daemon-reload"); err == nil {
		err = system("--quiet", "enable", "--now", name)
	}
	if err == nil {
		time.Sleep(650 * time.Millisecond)
		if serviceStatus(name) != "active" {
			err = errors.New("service did not stay active")
		}
	}
	if err != nil {
		fmt.Println("Inspect logs with: journalctl -u " + name + " -n 25 --no-pager")
		return fmt.Errorf("service start failed; use menu option 5 to remove this managed entry: %w", err)
	}

	return nil
}

func records() ([]record, error) { return recordsFrom(stateRoot) }
func recordsFrom(root string) ([]record, error) {
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var items []record
	for _, entry := range dirs {
		if !entry.IsDir() || !unitID.MatchString(entry.Name()) {
			continue
		}
		item, err := readRecord(root, entry.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		items = append(items, withCurrentPorts(item))
	}
	return items, nil
}

func readRecord(root, name string) (record, error) {
	var item record
	if !unitID.MatchString(name) {
		return item, errors.New("invalid unit name")
	}
	raw, err := os.ReadFile(filepath.Join(root, name, "meta.json"))
	if err != nil {
		return item, err
	}
	if err := json.Unmarshal(raw, &item); err != nil {
		return item, err
	}
	if item.Name != name {
		return item, errors.New("unit name does not match stored record")
	}
	return item, nil
}

func serviceStatus(unit string) string {
	out, _ := exec.Command("systemctl", "is-active", unit).Output()
	status := strings.TrimSpace(string(out))
	if status == "" {
		return "unknown"
	}
	return status
}
func showRecords() ([]record, error) {
	items, err := records()
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		fmt.Println("No managed RevLink tunnels on this server.")
	}
	for i, item := range items {
		item = displayState(item)
		fmt.Printf("%d. %s | %s | %s | %s | %s\n", i+1, item.Name, item.Kind, item.Transport, item.Endpoint, serviceStatus(item.Name+".service"))
	}
	return items, nil
}
func (m *menuReader) removeOne() error {
	items, err := showRecords()
	if err != nil || len(items) == 0 {
		return err
	}
	choices := make([]string, 0, len(items)+1)
	for _, item := range items {
		choices = append(choices, item.Name)
	}
	choices = append(choices, "Cancel")
	i, err := m.choice("Remove tunnel", choices...)
	if err != nil || i > len(items) {
		return err
	}
	return removeUnit(items[i-1].Name)
}
func removeCreatedFiles(name string) error {
	if !unitID.MatchString(name) {
		return errors.New("invalid unit name")
	}
	return os.RemoveAll(filepath.Join(stateRoot, name))
}
func removeUnit(name string) error {
	if !unitID.MatchString(name) {
		return errors.New("invalid unit name")
	}
	unit := name + ".service"
	path := filepath.Join(unitRoot, unit)
	stopErr := system("stop", unit)
	status := serviceStatus(unit)
	if status != "inactive" && status != "failed" {
		// A previous attempt may have removed the unit file before finishing.
		loadState, err := command("systemctl", "show", "-p", "LoadState", "--value", unit)
		if err != nil || loadState != "not-found" {
			return errors.Join(fmt.Errorf("cannot remove %s: service is %s", unit, status), stopErr)
		}
	}
	if _, err := os.Stat(path); err == nil {
		if err := system("disable", unit); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Retry any rules left behind by a crash or a failed stop hook while
	// the tunnel's ownership records are still available.
	if err := cleanRules(filepath.Join(stateRoot, name)); err != nil {
		return fmt.Errorf("service stopped but firewall cleanup failed for %s: %w", unit, err)
	}
	dropin := filepath.Join(path+".d", "45-revlink-port-conflict.conf")
	if err := os.Remove(dropin); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(path + ".d") // Removes the directory only when empty.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := system("daemon-reload"); err != nil {
		return err
	}
	if err := removeCreatedFiles(name); err != nil {
		return err
	}
	fmt.Println("Removed:", unit)
	return nil
}

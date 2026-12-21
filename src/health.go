package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Show only RevLink counters, not unit command lines or credentials.
func healthLines(raw string) []string {
	var rows []string
	latest := map[string]int{}
	for _, line := range strings.Split(raw, "\n") {
		for _, key := range []string{"Resources active=", "Health route=", "Health balancer ", "Bridge ready=", "Portal ready=", "Direct client active=", "Direct server active="} {
			i := strings.Index(line, key)
			if i < 0 {
				continue
			}
			v := line[i:]
			id := key
			if key == "Health route=" {
				id = strings.Fields(v[7:])[0]
			}
			if idx, ok := latest[id]; ok {
				rows[idx] = v
			} else {
				latest[id] = len(rows)
				rows = append(rows, v)
			}
			break
		}
	}
	return rows
}
func (m *menuReader) liveHealth() error {
	all, e := records()
	if e != nil {
		return e
	}
	if len(all) == 0 {
		fmt.Println("  No managed tunnels.")
		return nil
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			header("Live health")
			fmt.Println("  " + aqua("5s refresh") + "   counters since start   /   Enter to return")
			for _, r := range all {
				select {
				case <-stop:
					return
				default:
				}
				state := serviceStatus(r.Name + ".service")
				r = displayState(r)
				fmt.Printf("\n  %s  %s  %s  %s\n", aqua(r.Kind), r.Transport, r.Name, state)
				if state != "active" {
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				data, err := exec.CommandContext(ctx, "journalctl", "-u", r.Name+".service", "-n", "120", "--since", "30 seconds ago", "--no-pager", "-o", "cat").Output()
				cancel()
				if err != nil {
					fmt.Println("    journal unavailable")
					continue
				}
				rows := healthLines(string(data))
				if len(rows) == 0 {
					fmt.Println("    Waiting for recent counters...")
				}
				group := false
				for _, v := range rows {
					if strings.HasPrefix(v, "Health route=") {
						group = true
					}
				}
				for _, v := range rows {
					if group && !strings.HasPrefix(v, "Health ") {
						continue
					}
					fmt.Println("    " + v)
				}
			}
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()
	_, e = m.read("")
	close(stop)
	<-done
	return e
}

package main

import (
	"fmt"
	"strings"
)

// Keep the measurement path and ranking rules independent of terminal output.
func liveRanking(todo []probe, test func(probe, *sample) (sample, error), light ...bool) ([]sample, []string) {
	results := make(map[probe]sample)
	var step, total int
	var status string
	return rankedTwice(todo, func(v probe, previous *sample) (sample, error) {
		if tty {
			if len(light) > 0 && light[0] {
				header("Light test ~2 Mbps")
			} else if len(light) > 1 && light[1] {
				header("Quick / 0.4s per way")
			} else {
				header("Link benchmark")
			}
			fmt.Print(liveTable(todo, results, v, step, total, status))
			fmt.Println("  [s] Skip current    [q] Finish & choose completed routes")
		} else {
			fmt.Printf("  %2d/%d  %-32s ", step, total, status)
		}
		r, err := test(v, previous)
		if err != nil || r.score() <= 0 {
			results[v] = sample{}
			if !tty {
				fmt.Println("unavailable")
			}
		} else {
			results[v] = r
			if !tty {
				if r.Edge > 0 {
					fmt.Printf("selected %d | ", r.Edge)
				}
				fmt.Printf("RTT %.1f ms | DOWN %.1f | UP %.1f Mbps\n", r.RTT, r.Down, r.Up)
			}
		}
		return r, err
	}, func(i, n int, msg string) { step, total, status = i+1, n, msg })
}

func liveTable(todo []probe, results map[probe]sample, current probe, step, total int, status string) string {
	var b strings.Builder
	pos := 28 * step / total
	fmt.Fprintf(&b, "  %s%s  %2d/%d   %s\n", aqua(strings.Repeat("━", pos)), muted(strings.Repeat("─", 28-pos)), step, total, status)
	fmt.Fprintln(&b, "  "+muted("PROTOCOL")+"       "+aqua("DIRECT")+"                       "+paint("1;95", "REVERSE"))
	fmt.Fprintln(&b, muted("                 ID  RTT    DOWN      UP      ID  RTT    DOWN      UP"))
	ids := map[probe]int{}
	var order []string
	seen := map[string]bool{}
	for i, v := range todo {
		ids[v] = i + 1
		if !seen[v.m] {
			order = append(order, v.m)
			seen[v.m] = true
		}
	}
	cell := func(v probe) string {
		id, exists := ids[v]
		if !exists {
			return muted(fmt.Sprintf("%-29s", "   n/a"))
		}
		r, done := results[v]
		if v == current {
			state := "testing ..."
			if done {
				state = "retesting ..."
			}
			return aqua(fmt.Sprintf("%02d %-26s", id, state))
		}
		if !done {
			return muted(fmt.Sprintf("%02d %-26s", id, "-"))
		}
		if r.score() <= 0 {
			return gold(fmt.Sprintf("%02d %-26s", id, "unavailable"))
		}
		return fmt.Sprintf("%02d %5.1f %7.1f %7.1f    ", id, r.RTT, r.Down, r.Up)
	}
	for _, m := range order {
		title := label(m)
		if cloudMode(probe{m, true}.transport()) {
			for _, rev := range []bool{false, true} {
				if v := results[probe{m, rev}]; v.Edge > 0 {
					title = fmt.Sprintf("%s:%d", label(m), v.Edge)
				}
			}
			if results[probe{m, false}].Edge > 0 && results[probe{m, true}].Edge > 0 && results[probe{m, false}].Edge != results[probe{m, true}].Edge {
				title = label(m)
			}
		}
		fmt.Fprintf(&b, "  %-15s%s%s\n", title, cell(probe{m, false}), cell(probe{m, true}))
	}
	passed := 0
	for _, r := range results {
		if r.score() > 0 {
			passed++
		}
	}
	fmt.Fprintf(&b, "  %s    %s    %s\n", muted("RTT ms  /  Mbps"), lime(fmt.Sprintf("%d passed", passed)), gold(fmt.Sprintf("%d failed", len(results)-passed)))
	return b.String()
}

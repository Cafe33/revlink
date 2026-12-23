package main

import "strings"

// Only infer a role when all saved units agree. Never infer from IP geography.
func savedRole(list []record) int {
	role := 0
	for _, r := range list {
		next := 0
		switch {
		case strings.HasPrefix(r.Name, "revlink-v42-portal-") && !r.Entry:
			next = 1
		case strings.HasPrefix(r.Name, "revlink-v42-bridge-") && r.Entry:
			next = 2
		default:
			return 0
		}
		if role != 0 && role != next {
			return 0
		}
		role = next
	}
	return role
}

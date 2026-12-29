package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"time"
)

// Match a saved member even when its position in the active group changed.
func memberPort(p pair, active, query selection) response {
	if active.DataBase > 0 {
		p.Base = active.DataBase
	}
	if active.Compact {
		p.Compact = true
	}
	for i, m := range active.Group {
		if m.Reverse || m.Mode != query.MemberMode || !dynamicName(m.Mode) {
			continue
		}
		key, err := base64.RawURLEncoding.DecodeString(m.Session)
		if err == nil && len(key) == tokenLength && sharedID(key) == query.Session {
			return response{Note: strconv.Itoa(p.slot(i).port(m.Mode, false))}
		}
	}
	return response{Error: "selected member is absent from the active Kharej group"}
}

func verifyEndpoint(e startData) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	_, err := measureSavedMember(ctx, e, memberFlag(e, "--sni"), 0)
	return err
}
func resolveMember(root string, e startData) (startData, error) {
	first := verifyEndpoint(e)
	if first == nil {
		return e, nil
	}
	p, err := storedRoute(root)
	if err != nil {
		return e, errors.Join(first, err)
	}
	key, err := loadToken(filepath.Join(memberFlag(e, "--dir"), "token"))
	if err != nil {
		return e, err
	}
	p.back = false
	var result response
	err = p.rpc(selection{Mode: "member-port", Session: sharedID(key), MemberMode: e.Mode}, &result)
	if err != nil {
		return e, fmt.Errorf("saved endpoint: %v / outbound member lookup: %w", first, err)
	}
	port, err := strconv.Atoi(result.Note)
	if err != nil || port < 10000 || port > 65535 {
		return e, errors.New("invalid member port")
	}
	host, _, err := net.SplitHostPort(memberFlag(e, "--connect"))
	if err != nil {
		return e, err
	}
	for i, a := range e.Args {
		if a == "--connect" && i+1 < len(e.Args) {
			e.Args[i+1] = net.JoinHostPort(host, strconv.Itoa(port))
			return e, verifyEndpoint(e)
		}
	}
	return e, errors.New("missing member endpoint")
}

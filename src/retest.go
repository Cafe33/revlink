package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type savedRoute struct {
	Code, Secret, Domain string
	Callback             bool
	ViaCF                bool
	CDNControlHost       string `json:",omitempty"`
	CDNControlPort       int    `json:",omitempty"`
}

func (p pair) saveRoute(root string, s *selection) error {
	if !p.Split {
		return nil
	}
	if p.renew == "" {
		var b [32]byte
		if _, e := rand.Read(b[:]); e != nil {
			return e
		}
		p.renew = base64.RawURLEncoding.EncodeToString(b[:])
	}
	s.Renew = p.renew
	s.Callback = p.back
	if p.ctrl > 0 {
		p.Base = p.ctrl
	}
	if p.tested != nil {
		if err := persist(filepath.Join(root, "tested.json"), *p.tested); err != nil {
			return err
		}
	}
	return persist(filepath.Join(root, "retest.json"), savedRoute{Code: p.encode(), Secret: p.renew, Domain: p.domainName, Callback: p.back, ViaCF: p.viaCF, CDNControlHost: p.cdnControl.Host, CDNControlPort: p.cdnControl.Port})
}
func storedRoute(root string) (pair, error) {
	var v savedRoute
	b, e := os.ReadFile(filepath.Join(root, "retest.json"))
	if e != nil {
		return pair{}, e
	}
	if e = json.Unmarshal(b, &v); e != nil {
		return pair{}, e
	}
	p, e := parseCode(v.Code, true)
	if e != nil || !p.Split || !validRenew(v.Secret) {
		return pair{}, errors.New("invalid saved pairing")
	}
	if buf, err := os.ReadFile(filepath.Join(root, "tested.json")); err == nil {
		json.Unmarshal(buf, &p.tested)
	}
	p.renew = v.Secret
	p.domainName = v.Domain
	p.back = v.Callback
	p.viaCF = v.ViaCF
	p.cdnControl = controlEndpoint{v.CDNControlHost, v.CDNControlPort}
	if p.cdnControl.Port != 0 && !p.validControlEndpoint(p.cdnControl) {
		return pair{}, errors.New("invalid saved CDN control route")
	}
	if p.viaCF && !p.validFallback() {
		return pair{}, errors.New("invalid saved backup")
	}
	return p, nil
}
func validRenew(s string) bool {
	b, e := base64.RawURLEncoding.DecodeString(s)
	return e == nil && len(b) == 32
}
func (p *pair) renewRoute() error {
	return p.renewRouteWithCallback(true)
}
func (p *pair) renewRouteWithCallback(allowCallback bool) error {
	if !allowCallback {
		p.back = false
	}
	var reply response
	e := p.rpc(selection{Mode: "retest"}, &reply)
	if e != nil && allowCallback && !p.back && !p.viaCF && p.Iran != "" {
		p.back = true
		e = p.rpc(selection{Mode: "retest"}, &reply)
	}
	if e != nil {
		return e
	}
	note, compact := strings.CutPrefix(reply.Note, "c")
	base, e := strconv.Atoi(note)
	limit := 65535 - 2*stride
	if compact {
		limit = compactMaxBase
	}
	if e != nil || base < 10000 || base > limit {
		return errors.New("peer did not authorize retest")
	}
	p.ctrl = p.Base
	p.Base = base
	// A 4.5.16 Kharej moves retested routes into a five-port block.
	p.Compact = compact
	return nil
}

func hasNative(s selection) bool {
	if nativeLink(s.Mode) {
		return true
	}
	for _, x := range s.Group {
		if nativeLink(x.Mode) {
			return true
		}
	}
	return false
}

type maintenance struct {
	current *live
	config  selection
}
type maintenanceKey struct{}

func maintain(ctx context.Context, p pair, root, host string, run *live, s selection) error {
	defer restoreTargets(ctx, p, s.Ports)()
	if !p.Split || !validRenew(s.Renew) {
		defer run.stop()
		return <-run.done
	}
	current := &maintenance{run, s}
	defer func() { current.current.close() }()
	p.Until = time.Now().Add(365 * 24 * time.Hour).Unix()
	p.renew = s.Renew
	local := context.WithValue(ctx, maintenanceKey{}, current)
	for ctx.Err() == nil {
		e := servePair(local, p, root, host)
		if ctx.Err() != nil {
			return nil
		}
		if current.current == nil {
			return e
		}
		if e != nil {
			fmt.Println("Retest listener unavailable:", e)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(5 * time.Second):
		}
		p.Until = time.Now().Add(365 * 24 * time.Hour).Unix()
	}
	return nil
}
func authorizedRenew(s selection, secret string, ports []int) bool {
	return validRenew(secret) && subtle.ConstantTimeCompare([]byte(s.Renew), []byte(secret)) == 1 && (len(s.Ports) == 0 && len(s.Group) == 0 || slices.Equal(s.Ports, ports))
}

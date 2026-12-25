package api

import (
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/localsites/localsites/internal/secrets"
)

// Connector is a program that has asked to use LocalSites and what the person decided.
type Connector struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Team     string    `json:"team,omitempty"`
	Verified bool      `json:"verified"`
	Allowed  bool      `json:"allowed"` // false: denied
	Secrets  bool      `json:"secrets"` // may read passwords and other secrets without asking each time
	Look     bool      `json:"look"`    // may only look: requests that change something are refused, not asked
	Added    time.Time `json:"added"`
	LastUsed time.Time `json:"last_used"`
}

// connectors keeps the decisions in connectors.json (private to the person, replaced atomically).
type connectors struct {
	mu      sync.Mutex
	file    string // empty: kept in memory only
	loaded  bool
	items   map[string]*Connector
	asking  map[string]*askResult // one waiting question per program
	waiting []waiter              // programs turned away where the question is asked in a terminal (memory only)

	// sign makes the signature kept beside the file (connectors.sig), with a key other programs can't read.
	// nil where there is no such key (Linux, Windows, development builds): the file is then trusted as it is.
	sign    func([]byte) ([]byte, error)
	changed time.Time // when load found a list LocalSites didn't sign, and dropped it
	note    func()    // called once when that happens
}

// waiter is a program turned away until the person answers in a terminal.
type waiter struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	Path string    `json:"path"`
	At   time.Time `json:"-"`
}

const (
	maxWaiting = 20
	waitingFor = 10 * time.Minute
)

// pruneWaiting drops old entries; the caller holds mu.
func (c *connectors) pruneWaiting() {
	keep := c.waiting[:0]
	for _, w := range c.waiting {
		if time.Since(w.At) < waitingFor {
			keep = append(keep, w)
		}
	}
	c.waiting = keep
}

func (c *connectors) addWaiting(who Caller) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneWaiting()
	for i, w := range c.waiting {
		if w.ID == who.ID {
			c.waiting = append(c.waiting[:i], c.waiting[i+1:]...)
			break
		}
	}
	c.waiting = append(c.waiting, waiter{who.ID, who.Name, who.Path, time.Now()})
	if len(c.waiting) > maxWaiting {
		c.waiting = c.waiting[len(c.waiting)-maxWaiting:]
	}
}

func (c *connectors) waitList() []waiter {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneWaiting()
	return append([]waiter{}, c.waiting...)
}

// takeWaiting removes and returns the waiting program with this id.
func (c *connectors) takeWaiting(id string) (waiter, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneWaiting()
	for i, w := range c.waiting {
		if w.ID == id {
			c.waiting = append(c.waiting[:i], c.waiting[i+1:]...)
			return w, true
		}
	}
	return waiter{}, false
}

type askResult struct {
	done chan struct{}
	err  error
}

func (c *connectors) sigFile() string { return strings.TrimSuffix(c.file, ".json") + ".sig" }

// load reads the list once; the caller holds mu. It fails only while the signature can't be checked yet
// (the app hasn't handed over the key): nobody is known then, and the next call tries again.
func (c *connectors) load() error {
	if c.loaded {
		return nil
	}
	if c.items == nil {
		c.items = map[string]*Connector{}
	}
	if c.file == "" {
		c.loaded = true
		return nil
	}
	b, _ := os.ReadFile(c.file)
	if c.sign != nil {
		want, err := c.sign(b)
		if err != nil {
			return err
		}
		sig, serr := os.ReadFile(c.sigFile())
		got, _ := hex.DecodeString(string(sig))
		if !hmac.Equal(got, want) {
			c.loaded = true
			if len(b) == 0 && serr != nil { // nothing saved yet
				return nil
			}
			c.changed = time.Now()
			_ = c.save() // an empty list, signed: said once, not at every start
			if c.note != nil {
				c.note()
			}
			return nil
		}
	}
	c.loaded = true
	var list []Connector
	if json.Unmarshal(b, &list) == nil {
		for i := range list {
			c.items[list[i].ID] = &list[i]
		}
	}
	return nil
}

// listWait is how long a program waits for the app to hand over the key the list is checked with.
var listWait = 10 * time.Second

var errListLocked = errors.New("LocalSites can't check yet which programs are allowed: open the LocalSites app, then try again")

// ready waits until the list can be trusted, without holding mu.
func (c *connectors) ready(done <-chan struct{}) error {
	for deadline := time.Now().Add(listWait); ; {
		c.mu.Lock()
		err := c.load()
		c.mu.Unlock()
		if err == nil {
			return nil
		}
		if !time.Now().Before(deadline) {
			return errListLocked
		}
		select {
		case <-done:
			return errors.New("request cancelled")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (c *connectors) changedAt() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.load()
	return c.changed
}

// save writes the file; the caller holds mu.
func (c *connectors) save() error {
	if c.file == "" {
		return nil
	}
	list := make([]Connector, 0, len(c.items))
	for _, it := range c.items {
		list = append(list, *it)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Added.Before(list[j].Added) })
	b, _ := json.MarshalIndent(list, "", "  ")
	if c.sign != nil { // two files: a stop in between only means every program asks again
		sig, err := c.sign(b)
		if err != nil {
			return err
		}
		if err := writePrivate(c.sigFile(), []byte(hex.EncodeToString(sig))); err != nil {
			return err
		}
	}
	return writePrivate(c.file, b)
}

func writePrivate(file string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(file), ".connectors.*.tmp") // created 0600
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), file)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

func (c *connectors) get(id string) (Connector, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.load()
	if it, ok := c.items[id]; ok {
		return *it, true
	}
	return Connector{}, false
}

func (c *connectors) list() []Connector {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.load()
	out := make([]Connector, 0, len(c.items))
	for _, it := range c.items {
		out = append(out, *it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Added.Before(out[j].Added) })
	return out
}

// decide records the person's answer for a program (a new one is added; secrets stay off).
func (c *connectors) decide(who Caller, allowed bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.load(); err != nil {
		return err
	}
	now := time.Now()
	c.items[who.ID] = &Connector{ID: who.ID, Name: who.Name, Path: who.Path, Team: who.Team, Verified: who.Verified, Allowed: allowed, Added: now}
	return c.save()
}

func (c *connectors) update(id string, allowed, secrets, look *bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.load(); err != nil {
		return err
	}
	it, ok := c.items[id]
	if !ok {
		return errors.New("no such program")
	}
	if allowed != nil {
		it.Allowed = *allowed
	}
	if secrets != nil {
		it.Secrets = *secrets
	}
	if look != nil {
		it.Look = *look
	}
	return c.save()
}

func (c *connectors) remove(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.load(); err != nil {
		return err
	}
	if _, ok := c.items[id]; !ok {
		return errors.New("no such program")
	}
	delete(c.items, id)
	return c.save()
}

// reset forgets every program: each asks again the next time it connects.
func (c *connectors) reset() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.load(); err != nil {
		return err
	}
	c.items = map[string]*Connector{}
	return c.save()
}

// touch notes a use, at most once a minute so busy callers don't rewrite the file on every call.
func (c *connectors) touch(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.load()
	if it, ok := c.items[id]; ok && time.Since(it.LastUsed) >= time.Minute {
		it.LastUsed = time.Now()
		_ = c.save()
	}
}

func (s *Server) conn() *connectors {
	s.connOnce.Do(func() {
		s.conns = &connectors{asking: map[string]*askResult{}}
		if s.E.P.Data != "" {
			s.conns.file = filepath.Join(s.E.P.Data, "connectors.json")
		}
		if sg, ok := s.E.Secrets.(secrets.Signer); ok {
			s.conns.sign = func(b []byte) ([]byte, error) { return sg.Sign("connectors", b) }
			s.conns.note = s.recordListChanged
		}
	})
	return s.conns
}

// NoGate is for tests that run the service and its caller in one process: no program is told apart, so
// nothing waits at the gate.
func NoGate(net.Conn) Caller { return unsupportedCaller }

var errUnknownProgram = errors.New("LocalSites can't tell which program this is, so it can't let it in without the LocalSites app open to ask.")

// errNotKnown turns a first-time program away, the same words on every system that answers in a terminal.
func errNotKnown(name string) error {
	return errors.New("LocalSites doesn't know " + name + " yet. To let it in, run `localsites connections allow` in a terminal once, then try again.")
}

// appPresent: the app called within the last minute, so a question asked in it will be seen.
func (s *Server) appPresent() bool {
	return time.Since(time.Unix(0, s.appSeen.Load())) < time.Minute
}

// gate decides whether a program that isn't the app may go on. It returns the program's label for the
// activity feed and approval cards, and its saved record (so Secrets can be checked).
func (s *Server) gate(who Caller, done <-chan struct{}) (label string, rec Connector, err error) {
	label = who.Name
	if !who.Verified {
		label += " (not verified)"
	}
	cs := s.conn()
	if err := cs.ready(done); err != nil {
		return label, rec, err
	}
	if !askInApp { // no app to ask in: the person answers in a terminal
		if strings.HasPrefix(who.ID, "unknown:") {
			return label, rec, errUnknownProgram
		}
		if rec, ok := cs.get(who.ID); ok {
			if !rec.Allowed {
				return label, rec, errors.New("LocalSites doesn't allow " + who.Name + ". To change that, run `localsites connections remove \"" + who.Name + "\"` and then `localsites connections allow` in a terminal.")
			}
			cs.touch(who.ID)
			return label, rec, nil
		}
		cs.addWaiting(who)
		return label, rec, errNotKnown(who.Name)
	}
	if strings.HasPrefix(who.ID, "unknown:") {
		if terminalAnswers && !s.appPresent() {
			return label, rec, errUnknownProgram
		}
		// no way to tell such programs apart, so an answer can't be kept for "it": ask each time, keep nothing
		body, _ := json.Marshal(map[string]string{"program": who.Name, "signed_by": "not verified"})
		if err := s.pending.ask(true, "connections.allow", "connector", who.Name, body, done); err != nil {
			if errors.Is(err, errDenied) {
				return label, rec, errors.New("LocalSites didn't allow " + who.Name + " this time")
			}
			return label, rec, err
		}
		return label, rec, nil
	}
	if rec, ok := cs.get(who.ID); ok {
		if !rec.Allowed {
			return label, rec, errors.New("LocalSites doesn't allow " + who.Name + ". The person can allow it in Settings → Connections.")
		}
		cs.touch(who.ID)
		return label, rec, nil
	}
	if terminalAnswers {
		cs.addWaiting(who) // so `localsites connections allow` can answer too
		if !s.appPresent() {
			return label, rec, errNotKnown(who.Name)
		}
	}
	cs.mu.Lock()
	a, ok := cs.asking[who.ID]
	if !ok {
		a = &askResult{done: make(chan struct{})}
		cs.asking[who.ID] = a
		go func() { // not tied to the first request: every waiting call gets the same answer
			signed := who.Team
			if signed == "" {
				signed = "not verified"
			}
			body, _ := json.Marshal(map[string]string{"program": who.Name, "path": who.Path, "signed_by": signed})
			err := s.pending.ask(true, "connections.allow", "connector", who.Name, body, nil)
			switch {
			case err == nil:
				err = cs.decide(who, true)
			case errors.Is(err, errDenied):
				_ = cs.decide(who, false)
			}
			if terminalAnswers {
				cs.takeWaiting(who.ID)
			}
			cs.mu.Lock()
			delete(cs.asking, who.ID)
			cs.mu.Unlock()
			a.err = err
			close(a.done)
		}()
	}
	cs.mu.Unlock()
	select {
	case <-a.done:
	case <-done:
		return label, rec, errors.New("request cancelled")
	}
	if a.err != nil {
		if errors.Is(a.err, errDenied) {
			return label, rec, errors.New("LocalSites doesn't allow " + who.Name + ". The person can allow it in Settings → Connections.")
		}
		return label, rec, a.err
	}
	rec, _ = cs.get(who.ID)
	return label, rec, nil
}

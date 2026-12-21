package api

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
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
	Added    time.Time `json:"added"`
	LastUsed time.Time `json:"last_used"`
}

// connectors keeps the decisions in connectors.json (private to the person, replaced atomically).
type connectors struct {
	mu     sync.Mutex
	file   string // empty: kept in memory only
	loaded bool
	items  map[string]*Connector
	asking map[string]*askResult // one waiting question per program
}

type askResult struct {
	done chan struct{}
	err  error
}

func (c *connectors) load() {
	if c.loaded {
		return
	}
	c.loaded = true
	c.items = map[string]*Connector{}
	if c.file == "" {
		return
	}
	var list []Connector
	if b, err := os.ReadFile(c.file); err == nil && json.Unmarshal(b, &list) == nil {
		for i := range list {
			c.items[list[i].ID] = &list[i]
		}
	}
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
	f, err := os.CreateTemp(filepath.Dir(c.file), ".connectors.*.tmp") // created 0600
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), c.file)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

func (c *connectors) get(id string) (Connector, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	if it, ok := c.items[id]; ok {
		return *it, true
	}
	return Connector{}, false
}

func (c *connectors) list() []Connector {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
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
	c.load()
	now := time.Now()
	c.items[who.ID] = &Connector{ID: who.ID, Name: who.Name, Path: who.Path, Team: who.Team, Verified: who.Verified, Allowed: allowed, Added: now}
	return c.save()
}

func (c *connectors) update(id string, allowed, secrets *bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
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
	return c.save()
}

func (c *connectors) remove(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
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
	c.load()
	c.items = map[string]*Connector{}
	return c.save()
}

// touch notes a use, at most once a minute so busy callers don't rewrite the file on every call.
func (c *connectors) touch(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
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
	})
	return s.conns
}

// NoGate is for tests that run the service and its caller in one process: no program is told apart, so
// nothing waits at the gate (as on Windows today).
func NoGate(net.Conn) Caller { return unsupportedCaller }

// gate decides whether a program that isn't the app may go on. It returns the program's label for the
// activity feed and approval cards, and its saved record (so Secrets can be checked).
func (s *Server) gate(who Caller, done <-chan struct{}) (label string, rec Connector, err error) {
	label = who.Name
	if !who.Verified {
		label += " (not verified)"
	}
	cs := s.conn()
	if strings.HasPrefix(who.ID, "unknown:") {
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

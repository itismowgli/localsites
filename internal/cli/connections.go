package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/localsites/localsites/internal/api"
)

// connections lists the programs LocalSites has an answer for, forgets one, or (Windows, Linux) answers who is waiting.
func connections(c *api.Client, a []string) error {
	if len(a) == 0 {
		return show(c, "connectors.list", nil, printConnections)
	}
	switch a[0] {
	case "allow":
		return allowWaiting(c)
	case "remove":
		if len(a) < 2 {
			return errors.New("usage: localsites connections remove <name or id>")
		}
		list, err := savedConnections(c)
		if err != nil {
			return err
		}
		id, err := pickConnection(list, strings.Join(a[1:], " "))
		if err != nil {
			return err
		}
		_, err = c.Call("connectors.remove", map[string]any{"id": id})
		return err
	}
	return errors.New("usage: localsites connections [allow | remove <name or id>]")
}

type savedConnection struct {
	ID, Name, Path string
	Allowed        bool
}

func savedConnections(c *api.Client) ([]savedConnection, error) {
	b, err := c.Call("connectors.list", nil)
	if err != nil {
		return nil, err
	}
	var list []savedConnection
	return list, json.Unmarshal(b, &list)
}

func printConnections(b []byte) error {
	var list []savedConnection
	if err := json.Unmarshal(b, &list); err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("No program has asked to use LocalSites yet.")
	}
	for _, it := range list {
		state := "allowed"
		if !it.Allowed {
			state = "denied"
		}
		fmt.Printf("%-24s %-8s %s\n", it.Name, state, it.Path)
	}
	return nil
}

// pickConnection finds one program by its exact id, or by a name that only one program has.
func pickConnection(list []savedConnection, key string) (string, error) {
	var named []savedConnection
	for _, it := range list {
		if it.ID == key {
			return it.ID, nil
		}
		if strings.EqualFold(it.Name, key) {
			named = append(named, it)
		}
	}
	switch len(named) {
	case 0:
		return "", errors.New("no program called " + key)
	case 1:
		return named[0].ID, nil
	}
	msg := key + " is more than one program; use the id of one of these:"
	for _, it := range named {
		msg += "\n  " + it.ID
	}
	return "", errors.New(msg)
}

func allowWaiting(c *api.Client) error {
	if !askHere {
		fmt.Println("On this computer LocalSites asks in the app: Settings → Connections.")
		return nil
	}
	if !stdinIsConsole() {
		return errors.New("This question has to be answered at the keyboard, not piped in.")
	}
	b, err := c.Call("connections.waiting", nil)
	if err != nil {
		return err
	}
	var list []struct{ ID, Name, Path string }
	if err := json.Unmarshal(b, &list); err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("No program is waiting. Start the program that should connect, then run this again.")
		return nil
	}
	fmt.Println("A program that is let in can read your projects and ask for changes.")
	fmt.Println("This only shows that a terminal is open, not who is typing. Allow only programs you started yourself.")
	for _, w := range list {
		fmt.Printf("\n%s\n  %s\nTo allow it, type its name (%s). Press Enter to skip it: ", w.Name, w.Path, w.Name)
		line, err := readConsoleLine(90 * time.Second)
		if err != nil { // the unanswered read would swallow the next answer, so stop here; the program keeps waiting
			fmt.Println()
			return errors.New("no answer in 90 seconds, so nothing was changed. Run `localsites connections allow` again")
		}
		if _, err := c.Call("connections.answer", map[string]any{"id": w.ID, "allow": typedName(line, w.Name)}); err != nil {
			return err
		}
	}
	return nil
}

// typedName: the person allowed the program by typing its name; anything else skips it.
func typedName(line, name string) bool { return strings.TrimSpace(line) == name }

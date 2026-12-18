package engine

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/localsites/localsites/internal/addons"
	"github.com/localsites/localsites/internal/runtime"
)

// serviceProc maps a service name from the API to its supervised process name and a friendly label.
func (e *Engine) serviceProc(service string) (proc, label string, err error) {
	switch {
	case service == "apache":
		return procApache, "Apache", nil
	case service == "nginx":
		return procNginx, "nginx", nil
	case service == "mysql":
		return procMySQL, "MySQL", nil
	case strings.HasPrefix(service, "php-"):
		ver := strings.TrimPrefix(service, "php-")
		for _, v := range runtime.PHPVersions() {
			if v.Version == ver {
				return service, "PHP " + ver, nil
			}
		}
		return "", "", fmt.Errorf("PHP %s is not installed", ver)
	}
	if d, ok := addons.Find(service); ok {
		return addonProc(service), d.Name, nil
	}
	return "", "", errors.New("unknown service: use apache, nginx, mysql, php-<version> or an add-on id")
}

// RestartService restarts one service and leaves the others running: it stops that process, then
// Apply brings back whatever should be running (a stopped service that nothing needs stays stopped).
func (e *Engine) RestartService(service string) ([]string, error) {
	name, label, err := e.serviceProc(service)
	if err != nil {
		return nil, err
	}
	was := e.Sup.Status(name).Running
	if was {
		e.Sup.Stop(name, 15*time.Second)
	}
	log := e.Apply()
	if service == "mysql" && was && !e.Sup.Status(procMySQL).Running {
		if err := e.EnsureMySQL(); err != nil {
			return log, err
		}
	}
	state := "Restarted "
	if !was {
		state = "Started "
	}
	if !e.Sup.Status(name).Running {
		state = label + " is stopped: nothing needs it right now"
		return append([]string{state}, log...), nil
	}
	return append([]string{state + label}, log...), nil
}

// StopService stops one service and leaves the others running. Like stop-all it saves nothing: the next
// Apply, or a project that needs MySQL, starts it again. Holding applyMu keeps it from interleaving with Apply.
func (e *Engine) StopService(service string) ([]string, error) {
	name, label, err := e.serviceProc(service)
	if err != nil {
		return nil, err
	}
	e.applyMu.Lock() // order: applyMu before mysqlMu (Apply may call EnsureMySQL; nothing takes them the other way round)
	defer e.applyMu.Unlock()
	if !e.Sup.Status(name).Running {
		return []string{label + " is not running"}, nil
	}
	if service == "mysql" {
		e.mysqlMu.Lock()
		defer e.mysqlMu.Unlock()
		if e.Data != nil {
			e.Data.CloseConn("localsites")
		}
		e.Sup.Stop(name, 30*time.Second)
	} else {
		e.Sup.Stop(name, 15*time.Second)
	}
	return []string{"Stopped " + label}, nil
}

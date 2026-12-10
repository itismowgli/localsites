package engine

import (
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/localsites/localsites/internal/runtime"
)

// Typing php or composer in a terminal asks the service which PHP the folder gets (localsites which-php), on
// every run. Listing every project takes tens of milliseconds, so this answers from a list at most sitesTTL
// old; it is rebuilt at once when the settings or the services change.

const sitesTTL = 2 * time.Second

type sitesCache struct {
	mu   sync.Mutex
	at   time.Time
	gen  uint64
	rev  uint64
	list []SiteView
}

func (e *Engine) sitesCached() []SiteView {
	c := &e.sitesC
	gen, rev := e.Changes.Version(), e.Store.Rev()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.list == nil || gen != c.gen || rev != c.rev || time.Since(c.at) > sitesTTL {
		c.list, c.at, c.gen, c.rev = e.Sites(), time.Now(), gen, rev
	}
	return c.list
}

// PHPAnswer is sites.which_php: the PHP a terminal command in a folder uses.
type PHPAnswer struct {
	Version string `json:"version"`
	Bin     string `json:"bin"`
	Project string `json:"project"` // folder id, "" when the folder is in no project
	// The project's MySQL socket (MAMP's for a MAMP project), "" outside a project. The shims hand it to PHP.
	MySQLSocket string `json:"mysql_socket,omitempty"`
}

// WhichPHP finds the project that holds dir (the deepest one, so a worktree inside a project wins) and its
// PHP. Outside every project, or for a project with no PHP, Bin is "" and the caller decides.
func (e *Engine) WhichPHP(dir string) PHPAnswer {
	dir = realPath(dir)
	var best SiteView
	for _, s := range e.sitesCached() {
		if s.Path == "" { // "" would prefix-match every folder
			continue
		}
		p := realPath(s.Path)
		if (dir == p || strings.HasPrefix(dir, p+string(filepath.Separator))) && len(p) > len(realPath(best.Path)) {
			best = s
		}
	}
	a := PHPAnswer{Project: best.Folder}
	if best.Folder != "" {
		a.MySQLSocket = e.mysqlSocketFor(best)
	}
	if best.Folder != "" && best.PHP != "" {
		if php, ok := runtime.FindPHP(best.PHP); ok {
			a.Version, a.Bin = best.PHP, php.CLI
		}
	}
	return a
}

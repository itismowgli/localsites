package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strings"

	"github.com/localsites/localsites/internal/config"
	"github.com/localsites/localsites/internal/secrets"
)

// Protected keys: the real values leave a project's .env, live in LocalSites' encrypted store, and reach the
// project's PHP through a pipe (see services.FPMSecrets). What stays in .env is "NAME=". The store keeps the
// original lines, so putting one back restores the file exactly.

// EnvKey is one name in .env. Never its value.
type EnvKey struct {
	Name      string `json:"name"`
	Protected bool   `json:"protected"`
	Suggested bool   `json:"suggested,omitempty"` // looks like a key for an outside service
	Reason    string `json:"reason,omitempty"`    // why it can't be protected
}

// EnvKeys is what the Secrets page shows.
type EnvKeys struct {
	Keys        []EnvKey `json:"keys"`
	Unavailable string   `json:"unavailable,omitempty"` // why this project can't use it
	ConfigCache bool     `json:"config_cache"`          // Laravel saved its settings, keys included, in a plain file
}

type envLine struct {
	idx          int
	name, value  string
	raw, problem string // raw: without the line break
	empty        bool   // no value, whatever problem it has; note is a comment in its place
	note         string
}

var (
	envLineRe = regexp.MustCompile(`^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*?)\s*$`)
	envBare   = regexp.MustCompile(`^[^\s"'#$\\]+$`)
	envSingle = regexp.MustCompile(`^'([^'\\]*)'$`)
	envDouble = regexp.MustCompile(`^"([^"\\$]*)"$`)
)

// envLines reads .env for protecting: only values that every reader understands the same way count. The rest
// (escapes, references, comments behind a value, several lines) get a problem and are left alone.
func envLines(text string) []envLine {
	var out []envLine
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		raw := strings.TrimSuffix(lines[i], "\r")
		m := envLineRe.FindStringSubmatch(raw)
		if m == nil {
			continue
		}
		l := envLine{idx: i, name: m[1], raw: raw}
		v := m[2]
		switch {
		case v == "" || v == `""` || v == "''":
			l.empty = true
		case v[0] == '#':
			l.empty, l.note, l.problem = true, v, "special characters or a comment"
		case (v[0] == '"' || v[0] == '\'') && strings.Count(v, v[:1]) == 1:
			l.problem = "several lines"
			for i++; i < len(lines) && !strings.Contains(lines[i], v[:1]); i++ {
			}
		case envBare.MatchString(v):
			l.value = v
		case envSingle.MatchString(v):
			l.value = envSingle.FindStringSubmatch(v)[1]
		case envDouble.MatchString(v):
			l.value = envDouble.FindStringSubmatch(v)[1]
		default:
			l.problem = "special characters or a comment"
		}
		if l.problem == "" && l.value != "" {
			l.problem = valueProblem(l.value)
		}
		out = append(out, l)
	}
	for i := range out {
		n := out[i].name
		for j := range out {
			if i != j && out[j].name == n {
				out[i].problem = "in .env more than once"
			}
		}
		if strings.Contains(text, "${"+n+"}") {
			out[i].problem = "used by another line"
		}
		if browserKey(n) {
			out[i].problem = "visitors’ browsers get it"
		}
	}
	return out
}

// valueProblem says why PHP couldn't be given v exactly (PHP-FPM reads its settings line by line, and takes a
// leading $ as the name of a variable).
func valueProblem(v string) string {
	switch {
	case strings.ContainsAny(v, "\n\r\x00"):
		return "several lines"
	case strings.HasPrefix(v, "$"):
		return "starts with $"
	case len(v) > 8<<10:
		return "too long"
	}
	return ""
}

// typedKeys are the names with a value of their own in .env, readable or not.
func typedKeys(lines []envLine) map[string]bool {
	m := map[string]bool{}
	for _, l := range lines {
		m[l.name] = m[l.name] || !l.empty
	}
	return m
}

// putSite saves s but keeps the pointer to its protected keys as it is now: s may be a copy from before they were
// saved, and without the pointer they are lost. A new entry has none: a second pointer to the same keys could delete them.
func putSite(c *config.Config, folder string, s *config.Site) {
	s.SecretID, s.SecretNames = "", nil
	if cur := c.Sites[folder]; cur != nil {
		s.SecretID, s.SecretNames = cur.SecretID, cur.SecretNames
	}
	c.Sites[folder] = s
}

func browserKey(name string) bool {
	for _, p := range []string{"NEXT_PUBLIC_", "VITE_", "MIX_", "PUBLIC_", "NUXT_PUBLIC_", "REACT_APP_", "EXPO_PUBLIC_"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// shownKey: keys made to be shown in pages (Stripe's publishable key, maps, captcha). Masking them would break the page.
func shownKey(name, value string) bool {
	for _, w := range []string{"PUBLIC", "PUBLISHABLE", "SITE_KEY", "SITEKEY", "MAPS", "PUSHER_APP_KEY"} {
		if strings.Contains(name, w) {
			return true
		}
	}
	return name == "STRIPE_KEY" || strings.HasPrefix(value, "pk_")
}

// suggestKey: keys for outside services. Database passwords only work on this computer, and php artisan needs APP_KEY.
func suggestKey(name string) bool {
	return secretName(name) && name != "APP_KEY" && !strings.HasPrefix(name, "DB_") && !strings.HasPrefix(name, "REDIS_") && !browserKey(name)
}

func laravelCache(dir string) string { return filepath.Join(dir, "bootstrap", "cache", "config.php") }

func (e *Engine) envSite(folder string) (SiteView, string, error) {
	s, ok := e.siteByFolder(folder)
	why := ""
	switch {
	case !ok:
		return s, "", errors.New("unknown project")
	case goruntime.GOOS == "windows":
		why = "This isn’t available on Windows yet."
	case s.WorktreeOf != "":
		why = "Protect keys in the main project. Its worktrees get them too."
	case s.ServedBy != "":
		why = "Laravel Valet serves this project, so LocalSites can’t hand it the keys."
	case s.Runtime == "app":
		why = "Other programs can read what a Node or custom dev server is started with, so its keys would not be protected."
	case s.Runtime != "php":
		why = "This only works for PHP projects."
	case s.Type == KindWordPress:
		why = "WordPress keeps its keys in wp-config.php. That isn’t supported yet."
	case !exists(filepath.Join(s.Path, ".env")):
		why = "This project has no .env file."
	}
	return s, why, nil
}

// EnvKeys lists the names in a project's .env.
func (e *Engine) EnvKeys(folder string) (EnvKeys, error) {
	s, why, err := e.envSite(folder)
	out := EnvKeys{Keys: []EnvKey{}, Unavailable: why}
	if err != nil || why != "" {
		return out, err
	}
	b, err := config.ReadProjectFile(filepath.Join(s.Path, ".env"))
	if err != nil {
		return out, err
	}
	out.ConfigCache = exists(laravelCache(s.Path))
	saved := e.Store.Get().Sites[folder]
	seen, lines := map[string]bool{}, envLines(string(b))
	typed := typedKeys(lines)
	for _, l := range lines {
		prot := saved != nil && slices.Contains(saved.SecretNames, l.name)
		if seen[l.name] || l.value == "" && l.problem == "" && !prot {
			continue
		}
		seen[l.name] = true
		k := EnvKey{Name: l.name, Protected: prot && !typed[l.name], Reason: l.problem}
		if k.Protected {
			k.Reason = ""
		}
		k.Suggested = !k.Protected && k.Reason == "" && suggestKey(l.name) && !shownKey(l.name, l.value) && !ordinaryWord(l.value)
		out.Keys = append(out.Keys, k)
	}
	if saved != nil {
		for _, n := range saved.SecretNames { // its line was deleted from .env; LocalSites still has it
			if !seen[n] {
				out.Keys = append(out.Keys, EnvKey{Name: n, Protected: true})
			}
		}
	}
	return out, nil
}

// envStore reads the saved lines of a project: name to original line.
func (e *Engine) envStore(id string) (map[string]string, error) {
	m := map[string]string{}
	if id == "" {
		return m, nil
	}
	e.envCacheMu.Lock()
	cached, ok := e.envCache[id]
	seq := e.envCacheSeq
	e.envCacheMu.Unlock()
	if ok {
		return maps.Clone(cached), nil
	}
	v, err := e.Secrets.Get(id)
	if errors.Is(err, secrets.ErrNotFound) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(v), &m); err != nil {
		return nil, err
	}
	e.envCacheMu.Lock()
	defer e.envCacheMu.Unlock()
	if seq == e.envCacheSeq { // otherwise something was saved meanwhile, and what was read may be the old value
		e.setEnvCache(id, m)
	}
	return m, nil
}

// cacheEnv remembers what the store holds for id; nil forgets it.
func (e *Engine) cacheEnv(id string, m map[string]string) {
	e.envCacheMu.Lock()
	defer e.envCacheMu.Unlock()
	e.setEnvCache(id, m)
}

func (e *Engine) setEnvCache(id string, m map[string]string) {
	e.envCacheSeq++
	if e.envCache == nil {
		e.envCache = map[string]map[string]string{}
	}
	if m == nil {
		delete(e.envCache, id)
	} else {
		e.envCache[id] = maps.Clone(m)
	}
}

// saveEnvStore writes the lines and reads them back: only then may anything leave .env.
func (e *Engine) saveEnvStore(id string, m map[string]string) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := e.Secrets.Set(id, string(b)); err != nil { // what is remembered stays: running sites need it
		return err
	}
	if got, err := e.Secrets.Get(id); err != nil || got != string(b) {
		return errors.New("the keys could not be read back from the encrypted store; .env was not changed")
	}
	e.cacheEnv(id, m)
	return nil
}

func (e *Engine) saveSecretNames(folder, id string, names []string) error {
	return e.Store.Update(func(c *config.Config) error {
		s := c.Sites[folder]
		if s == nil {
			return errors.New("unknown project")
		}
		s.SecretID, s.SecretNames = id, names
		return nil
	})
}

// blankKeys empties the lines in .env text that hold exactly these values (by name) and changes nothing else.
func blankKeys(text string, vals map[string]string) string {
	lines := strings.Split(text, "\n")
	for _, l := range envLines(text) {
		if l.value == "" || vals[l.name] != l.value {
			continue
		}
		end := ""
		if strings.HasSuffix(lines[l.idx], "\r") {
			end = "\r"
		}
		lines[l.idx] = lines[l.idx][:strings.Index(lines[l.idx], "=")+1] + end
	}
	return strings.Join(lines, "\n")
}

// fillKeys puts the saved lines of names back where .env text has them empty; with add, also those it no longer has.
func fillKeys(text string, kept map[string]string, names []string, add bool) string {
	lines, parsed := strings.Split(text, "\n"), envLines(text)
	typed := typedKeys(parsed)
	for _, l := range parsed {
		if typed[l.name] || !slices.Contains(names, l.name) {
			continue
		}
		end := ""
		if strings.HasSuffix(lines[l.idx], "\r") {
			end = "\r"
		}
		lines[l.idx] = kept[l.name] + end
		if l.note != "" { // the comment gets a line of its own: behind the value, readers disagree about it
			lines[l.idx] = l.note + end + "\n" + lines[l.idx]
		}
	}
	text = strings.Join(lines, "\n")
	for _, n := range names {
		if _, there := typed[n]; !add || there {
			continue
		}
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += kept[n] + "\n"
	}
	return text
}

// keysBack checks .env text before LocalSites deletes its own copy: every name must have its saved line there, or
// a value the person typed since. It returns the names with a typed one.
func keysBack(text string, kept map[string]string, names []string) (typed []string, err error) {
	have := map[string][]string{}
	for _, l := range envLines(text) {
		if !l.empty {
			have[l.name] = append(have[l.name], l.raw)
		}
	}
	for _, n := range names {
		switch {
		case len(have[n]) == 0:
			return nil, fmt.Errorf("%s could not be put back in .env, so LocalSites keeps it and nothing was changed", n)
		case !slices.Contains(have[n], kept[n]):
			typed = append(typed, n)
		}
	}
	return typed, nil
}

// ProtectEnv moves the values of names out of .env. clearCache also deletes Laravel's saved settings, which
// hold the same values; without it a project that has them is refused.
func (e *Engine) ProtectEnv(folder string, names []string, clearCache bool) ([]string, error) {
	s, why, err := e.envSite(folder)
	switch {
	case err != nil:
		return nil, err
	case why != "":
		return nil, errors.New(why)
	case len(names) == 0:
		return nil, errors.New("choose at least one key")
	}
	e.envMu.Lock()
	defer e.envMu.Unlock()
	file := filepath.Join(s.Path, ".env")
	if exists(laravelCache(s.Path)) && !clearCache {
		return nil, errors.New("Laravel’s config cache holds these keys too. Clear it as part of this, or run php artisan config:clear first")
	}
	b, err := config.ReadProjectFile(file)
	if err != nil {
		return nil, err
	}
	if !s.Saved { // the names are kept in its entry
		site := s.Site
		if err := e.Store.Update(func(c *config.Config) error {
			if c.Sites[folder] == nil {
				c.Sites[folder] = &site
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	saved := e.Store.Get().Sites[folder]
	id := saved.SecretID
	if id == "" {
		id = "env-" + secrets.Generate(16)
	}
	kept, err := e.envStore(id)
	if err != nil {
		return nil, err
	}
	all := slices.Clone(saved.SecretNames)
	found, vals := map[string]envLine{}, map[string]string{}
	for _, l := range envLines(string(b)) {
		found[l.name] = l
	}
	for _, n := range names {
		l, ok := found[n]
		switch {
		case !ok || l.empty:
			return nil, fmt.Errorf("%s has no value in .env", n)
		case l.problem != "":
			return nil, fmt.Errorf("%s can’t be protected: %s", n, l.problem)
		}
		kept[n], vals[n] = l.raw, l.value
		if !slices.Contains(all, n) {
			all = append(all, n)
		}
	}
	if err := e.saveEnvStore(id, kept); err != nil {
		return nil, err
	}
	if err := e.saveSecretNames(folder, id, all); err != nil {
		return nil, err
	}
	if now, err := config.ReadProjectFile(file); err != nil || string(now) != string(b) {
		return nil, errors.New(".env changed while this ran, so nothing was taken out of it. Try again")
	}
	if err := writeFileAtomic(file, []byte(blankKeys(string(b), vals))); err != nil {
		return nil, fmt.Errorf(".env was not changed: %w", err)
	}
	log := []string{fmt.Sprintf("%s: %s moved out of .env", s.Name, strings.Join(names, ", "))}
	for _, f := range envBackups(s.Path, e.envBackupDir(folder)) { // LocalSites' own .env backups hold the same values
		old, err := config.ReadProjectFile(f)
		if err == nil {
			text := blankKeys(string(old), vals)
			err = writeFileAtomic(f, []byte(text))
			for _, n := range names {
				if v := found[n].value; err == nil && len(v) >= minSecretLen && strings.Contains(text, v) {
					err = errors.New("written in a way LocalSites doesn’t change")
				}
			}
		}
		if err != nil {
			log = append(log, "The backup "+f+" still holds these keys: "+err.Error())
			continue
		}
		for _, l := range envLines(string(old)) { // undoing a change needs it, so it stays
			if v, ok := vals[l.name]; ok && !l.empty && l.value != v {
				log = append(log, "The backup "+f+" keeps an older value of "+l.name)
			}
		}
	}
	if clearCache {
		if err := os.Remove(laravelCache(s.Path)); err != nil && !errors.Is(err, os.ErrNotExist) {
			log = append(log, "Laravel’s config cache still holds these keys: "+err.Error())
		}
	}
	return e.applyKeys(folder, log), nil
}

// applyKeys applies a change of keys. It returns the change's own lines (the first says what was done, the others
// need the person's attention) and says when the site still runs with the keys it had.
func (e *Engine) applyKeys(folder string, log []string) []string {
	applied := e.Apply()
	if s, ok := e.siteByFolder(folder); ok {
		for _, l := range applied { // only what is about these keys
			if strings.HasPrefix(l, "Protected keys: ") || strings.HasPrefix(l, s.Name+" runs without its protected keys") || strings.HasPrefix(l, "PHP "+s.PHP+" failed to start") {
				log = append(log, l)
			}
		}
		if why, refused := e.phpRefused.Load(s.PHP); refused {
			log = append(log, fmt.Sprintf("The site still runs with the keys it had, because PHP didn’t take its new settings (%s)", why))
		}
	}
	return log
}

// UnprotectEnv puts the original lines back (all of them when names is empty). A value typed into .env since then stays.
func (e *Engine) UnprotectEnv(folder string, names []string) ([]string, error) {
	log, err := e.unprotectEnv(folder, names)
	if err != nil {
		return nil, err
	}
	return e.applyKeys(folder, log), nil
}

func (e *Engine) unprotectEnv(folder string, names []string) ([]string, error) {
	e.envMu.Lock()
	defer e.envMu.Unlock()
	s, ok := e.siteByFolder(folder)
	saved := e.Store.Get().Sites[folder]
	if !ok || saved == nil || len(saved.SecretNames) == 0 {
		return nil, errors.New("this project has no protected keys")
	}
	if len(names) == 0 {
		names = saved.SecretNames
	}
	kept, err := e.envStore(saved.SecretID)
	if err != nil {
		return nil, err
	}
	file := filepath.Join(s.Path, ".env")
	b, err := config.ReadProjectFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, n := range names {
		if _, ok := kept[n]; !ok || !slices.Contains(saved.SecretNames, n) {
			return nil, fmt.Errorf("LocalSites has no saved value for %s", n)
		}
	}
	text := fillKeys(string(b), kept, names, true)
	typed, err := keysBack(text, kept, names)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(file, []byte(text)); err != nil {
		return nil, err
	}
	if now, err := config.ReadProjectFile(file); err != nil || string(now) != text { // something else wrote it just now
		return nil, errors.New(".env changed while this ran, so LocalSites still keeps the keys. Try again")
	}
	// Protecting emptied these too, and undoing a database connection puts one back as .env.
	for _, f := range envBackups(s.Path, e.envBackupDir(folder)) {
		old, err := config.ReadProjectFile(f)
		if err == nil {
			err = writeFileAtomic(f, []byte(fillKeys(string(old), kept, names, false)))
		}
		if err != nil { // the keys stay saved, so nothing is lost; asking again finishes it
			return nil, fmt.Errorf("the keys are back in .env, but not in the backup %s: %w", f, err)
		}
	}
	id, left := saved.SecretID, slices.DeleteFunc(slices.Clone(saved.SecretNames), func(n string) bool { return slices.Contains(names, n) })
	if len(left) == 0 {
		id, left = "", nil
	}
	if err := e.saveSecretNames(folder, id, left); err != nil {
		return nil, err
	}
	if len(left) == 0 {
		_ = e.Secrets.Delete(saved.SecretID)
		e.cacheEnv(saved.SecretID, nil)
	} else {
		for _, n := range names {
			delete(kept, n)
		}
		_ = e.saveEnvStore(id, kept)
	}
	log := []string{fmt.Sprintf("%s: %s back in .env", s.Name, strings.Join(names, ", "))}
	if len(typed) > 0 {
		log = append(log, strings.Join(typed, ", ")+" already had a new value in .env; that one stays")
	}
	return log, nil
}

// ReplaceEnvKey gives a protected key a new value. It never touches .env.
func (e *Engine) ReplaceEnvKey(folder, name, value string) ([]string, error) {
	value = strings.TrimSpace(value)
	line := name + "=" + value
	switch {
	case value == "":
		return nil, errors.New("paste the new key")
	case valueProblem(value) != "":
		return nil, errors.New("this value can’t be used: " + valueProblem(value))
	case envBare.MatchString(value):
	case !strings.ContainsAny(value, `'\`):
		line = name + "='" + value + "'"
	default:
		return nil, errors.New("this value can’t be used: it mixes quotes or backslashes")
	}
	log, err := func() ([]string, error) {
		e.envMu.Lock()
		defer e.envMu.Unlock()
		saved := e.Store.Get().Sites[folder]
		if saved == nil || !slices.Contains(saved.SecretNames, name) {
			return nil, errors.New("that key isn’t protected")
		}
		kept, err := e.envStore(saved.SecretID)
		if err != nil {
			return nil, err
		}
		kept[name] = line
		return []string{name + " has a new value"}, e.saveEnvStore(saved.SecretID, kept)
	}()
	if err != nil {
		return nil, err
	}
	return e.applyKeys(folder, log), nil
}

// protectedValues are the values to hand to a project's PHP. A value typed into .env wins, and code from a pull
// request (often a stranger's) gets none.
func (e *Engine) protectedValues(cfg config.Config, s SiteView) (map[string]string, error) {
	folder := s.Folder
	if s.WorktreeOf != "" {
		folder = s.WorktreeOf
	}
	saved := cfg.Sites[folder]
	if saved == nil || len(saved.SecretNames) == 0 || s.PullRequest > 0 {
		return nil, nil
	}
	kept, err := e.envStore(saved.SecretID)
	if err != nil {
		return nil, err
	}
	b, _ := config.ReadProjectFile(filepath.Join(s.Path, ".env"))
	own := typedKeys(envLines(string(b)))
	out := map[string]string{}
	for _, n := range saved.SecretNames {
		if l := envLines(kept[n]); len(l) == 1 && l[0].value != "" && !own[n] {
			out[n] = l[0].value
		}
	}
	return out, nil
}

// SecretsUnlocked hands protected keys to PHP that started before the app opened the encrypted store.
func (e *Engine) SecretsUnlocked() {
	if e.Store == nil {
		return
	}
	if len(e.sitesWithKeys()) > 0 {
		e.Apply()
	}
}

// sitesWithKeys are the projects that have protected keys.
func (e *Engine) sitesWithKeys() []string {
	var out []string
	for f, s := range e.Store.Get().Sites {
		if len(s.SecretNames) > 0 {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out
}

// keysWithoutProject reports protected keys whose project folder is gone, for example renamed in Finder.
func (e *Engine) keysWithoutProject(sites []SiteView) []Check {
	var out []Check
	hidden := e.Store.Get().Settings.Hidden
	for _, f := range e.sitesWithKeys() {
		if !slices.Contains(hidden, f) && !slices.ContainsFunc(sites, func(s SiteView) bool { return s.Folder == f }) {
			out = append(out, Check{Area: "Services", Name: "Protected keys of " + f, Status: "warn", Detail: "its folder isn’t there, but LocalSites still keeps its keys",
				Fix: "Renamed it outside LocalSites? Give the folder its old name back, then use Rename in the project’s menu, so the keys move with it"})
		}
	}
	return out
}

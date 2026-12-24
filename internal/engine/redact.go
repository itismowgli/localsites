package engine

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// minSecretLen is a limit: values shorter than this are not cut out of logs, because they
// would also hide ordinary words ("true", "root", "local").
const minSecretLen = 8

// secretName mirrors secretKey in internal/api/approvals.go (engine cannot import api): names whose values are secret.
func secretName(k string) bool {
	k = strings.ToLower(k)
	for _, w := range []string{"password", "secret", "token", "key"} {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

// parseEnv reads KEY=VALUE lines of a .env file. ${} references are not followed.
func parseEnv(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		out[strings.TrimSpace(k)] = v
	}
	return out
}

// secretValues maps each secret value to its name: every value in envVars (LocalSites' own settings),
// plus secret-named entries of .env and .env.local in each project folder. Reads files only.
func secretValues(envVars []map[string]string, dirs []string) map[string]string {
	vals := map[string]string{}
	add := func(k, v string) {
		if len(v) >= minSecretLen {
			vals[v] = k
		}
	}
	for _, env := range envVars {
		for k, v := range env {
			add(k, v)
		}
	}
	for _, dir := range dirs {
		for _, f := range []string{".env", ".env.local"} {
			path := filepath.Join(dir, f)
			if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 { // a pipe would block
				continue
			}
			b, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			for k, v := range parseEnv(string(b)) {
				if secretName(k) {
					add(k, v)
				}
			}
		}
	}
	return vals
}

// redactWith replaces each value by [secret NAME], longest first so a value holding another goes whole.
func redactWith(vals map[string]string, text string) string {
	if len(vals) == 0 {
		return text
	}
	keys := make([]string, 0, len(vals))
	for v := range vals {
		keys = append(keys, v)
	}
	sort.Slice(keys, func(i, j int) bool {
		return len(keys[i]) > len(keys[j]) || len(keys[i]) == len(keys[j]) && keys[i] < keys[j]
	})
	pairs := make([]string, 0, 2*len(keys))
	for _, v := range keys {
		pairs = append(pairs, v, "[secret "+vals[v]+"]")
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// redactor reads the secrets once and returns a function that cuts them out of log lines and command output.
func (e *Engine) redactor() func(string) string {
	var envs []map[string]string
	var dirs []string
	for _, c := range e.Store.Get().Sites {
		envs = append(envs, c.EnvVars)
		kept, err := e.envStore(c.SecretID)
		if err != nil && len(c.SecretNames) > 0 { // what can't be read can't be cut out either
			return func(text string) string {
				if text == "" {
					return ""
				}
				return "Hidden until you open LocalSites: this may hold a protected key, and those are locked now."
			}
		}
		if err == nil {
			vals := map[string]string{}
			for n, line := range kept {
				if l := envLines(line); len(l) == 1 {
					vals[n] = l[0].value
				}
			}
			envs = append(envs, vals)
		}
	}
	for _, s := range e.Sites() {
		dirs = append(dirs, s.Path)
	}
	vals := secretValues(envs, dirs)
	return func(text string) string { return redactWith(vals, text) }
}

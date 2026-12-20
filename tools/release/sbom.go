package main

import (
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/localsites/localsites/internal/version"
)

// The parts list of a release (an SBOM, in the CycloneDX format), one for each platform.
type sbom struct {
	Format      string `json:"bomFormat"`
	SpecVersion string `json:"specVersion"`
	Version     int    `json:"version"`
	Metadata    struct {
		Component sbomPart `json:"component"`
	} `json:"metadata"`
	Components []sbomPart `json:"components"`
}

type sbomPart struct {
	Type       string     `json:"type"`
	Name       string     `json:"name"`
	Version    string     `json:"version"`
	PURL       string     `json:"purl,omitempty"`
	Properties []sbomProp `json:"properties,omitempty"`
}

type sbomProp struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// vendoredJS finds "/* name 1.2.3 (" in the first line of a JavaScript library kept in the repository.
var vendoredJS = regexp.MustCompile(`^/\* (\S+) (\d+\.\d+\.\d+) \(`)

// writeSBOM lists what the Go programs under dir were built from, read from the programs themselves.
func writeSBOM(dir, platform, out string) error {
	parts := map[string]sbomPart{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := buildinfo.ReadFile(p)
		if err != nil {
			return nil // not a Go program
		}
		add := func(name, version, sum string) {
			c := sbomPart{Type: "library", Name: name, Version: version, PURL: "pkg:golang/" + name + "@" + version}
			if sum != "" { // the checksum go.sum has
				c.Properties = []sbomProp{{"localsites:go.sum", sum}}
			}
			parts[c.PURL] = c
		}
		add("std", strings.TrimPrefix(info.GoVersion, "go"), "")
		for _, m := range info.Deps {
			var r *debug.Module = m
			if m.Replace != nil {
				r = m.Replace
			}
			add(r.Path, r.Version, r.Sum)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(parts) < 2 {
		return errors.New("no Go program with its parts recorded in " + dir)
	}
	js, _ := filepath.Glob("desktop/frontend/dist/vendor/*.js")
	for _, f := range js {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		g := vendoredJS.FindSubmatch(b)
		if g == nil {
			return errors.New(f + " doesn't start with its name and version, so the parts list would miss it")
		}
		c := sbomPart{Type: "library", Name: string(g[1]), Version: string(g[2])}
		c.PURL = "pkg:npm/" + strings.Replace(c.Name, "@", "%40", 1) + "@" + c.Version
		parts[c.PURL] = c
	}
	s := sbom{Format: "CycloneDX", SpecVersion: "1.6", Version: 1}
	s.Metadata.Component = sbomPart{Type: "application", Name: "LocalSites", Version: version.Version}
	for _, c := range parts {
		s.Components = append(s.Components, c)
	}
	sort.Slice(s.Components, func(i, j int) bool { return s.Components[i].PURL < s.Components[j].PURL })
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	file := filepath.Join(out, "LocalSites-"+version.Version+"-"+platform+".sbom.json")
	if err := os.WriteFile(file, append(b, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("Wrote %s (%d parts)\n", file, len(s.Components))
	return nil
}

func sbomCmd(args []string) error {
	fs := flag.NewFlagSet("sbom", flag.ExitOnError)
	out := fs.String("out", "dist/release", "folder with the release files")
	_ = fs.Parse(args)
	if fs.NArg() != 2 {
		return errors.New("usage: release sbom -out DIR APP PLATFORM")
	}
	return writeSBOM(fs.Arg(0), fs.Arg(1), *out)
}

// Command notices writes the licenses of what OpenEdge ships and did not
// write: the Go modules linked in its programs, the npm packages of the
// browser's bundle and Go itself. Their licenses ask that their text goes with
// the program.
//
// It fails when a license is missing or is not one of those accepted below: a
// new dependency that would bind who installs OpenEdge is a decision, not a
// side effect of an update.
//
//	go run ./scripts/notices -npm services/web-ui -o FILE     # everything (a release)
//	go run ./scripts/notices -o FILE                          # Go only (the core-api image)
//	go run ./scripts/notices -go=false -npm DIR -o FILE       # npm only (the web-ui image)
//	go run ./scripts/notices -npm services/web-ui -check      # the licenses' names (CI)
//
// The npm packages are read from package-lock.json, their texts from
// node_modules (npm ci), which -check does without. It needs no network once
// the modules are downloaded.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// accepted are the licenses that ask for no more than their text (and, MPL and
// EPL, that changes to their own files stay available, at the address printed
// with them).
var accepted = map[string]bool{
	"0BSD": true, "Apache-2.0": true, "BSD-2-Clause": true, "BSD-3-Clause": true, "BlueOak-1.0.0": true,
	"CC0-1.0": true, "EPL-2.0": true, "ISC": true, "MIT": true, "MPL-2.0": true, "OFL-1.1": true, "Unlicense": true, "Zlib": true,
}

// component is one thing of somebody else's.
type component struct {
	Name, Version, Source, License string
	Texts                          []string
}

func main() {
	npm := flag.String("npm", "", "folder with the package-lock.json and node_modules of the interface")
	withGo := flag.Bool("go", true, "the Go modules")
	out := flag.String("o", "", "file to write (default: the standard output)")
	check := flag.Bool("check", false, "only check the licenses, and list them")
	flag.Parse()
	if err := run(*withGo, *npm, *out, *check); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(withGo bool, npm, out string, check bool) error {
	var list []component
	var err error
	if withGo {
		if list, err = goModules(context.Background(), "./services/..."); err != nil {
			return err
		}
	}
	if npm != "" {
		packages, err := npmPackages(npm, check)
		if err != nil {
			return err
		}
		list = append(list, packages...)
	}
	if problems := refuse(list, !check); len(problems) > 0 {
		return fmt.Errorf("%s\n\nA license that is not in the list of scripts/notices/main.go needs a decision: "+
			"replace the dependency, or add its license there and say why in the pull request", strings.Join(problems, "\n"))
	}
	if check {
		for i := range list {
			fmt.Printf("%-14s %s %s\n", list[i].License, list[i].Name, list[i].Version)
		}
		return nil
	}
	var b bytes.Buffer
	write(&b, list)
	if out == "" {
		_, err := os.Stdout.Write(b.Bytes())
		return err
	}
	return os.WriteFile(out, b.Bytes(), 0o644) //nolint:gosec // to be read by everybody
}

// refuse lists what may not be shipped as it is.
func refuse(list []component, texts bool) []string {
	var problems []string
	for i := range list {
		c := &list[i]
		switch {
		case c.License == "":
			problems = append(problems, fmt.Sprintf("%s %s: no license found, or not one this program knows", c.Name, c.Version))
		case !acceptable(c.License):
			problems = append(problems, fmt.Sprintf("%s %s: %s is not an accepted license", c.Name, c.Version, c.License))
		case texts && len(c.Texts) == 0 && !textless(c.License):
			problems = append(problems, fmt.Sprintf("%s %s: %s, but its text is not in the package", c.Name, c.Version, c.License))
		}
	}
	return problems
}

// textless are the licenses that ask for nothing at all.
func textless(license string) bool {
	return license == "0BSD" || license == "CC0-1.0" || license == "Unlicense"
}

// acceptable reads an SPDX expression: any side of an OR, every side of an AND.
func acceptable(expr string) bool {
	expr = strings.TrimSpace(expr)
	if strings.HasPrefix(expr, "(") && strings.HasSuffix(expr, ")") {
		expr = expr[1 : len(expr)-1]
	}
	if strings.ContainsAny(expr, "()") {
		return false // nested: a person reads it
	}
	for _, side := range strings.Split(expr, " OR ") {
		all := true
		for _, l := range strings.Split(side, " AND ") {
			all = all && accepted[strings.TrimSpace(l)]
		}
		if all {
			return true
		}
	}
	return false
}

// goModules are the modules the programs matching pattern are made of, and Go.
func goModules(ctx context.Context, pattern string) ([]component, error) {
	cmd := exec.CommandContext(ctx, "go", "list", "-deps", "-f", //nolint:gosec // a pattern of ours
		`{{with .Module}}{{if not .Main}}{{.Path}}{{"\t"}}{{.Version}}{{"\t"}}{{.Dir}}{{end}}{{end}}`, pattern)
	cmd.Stderr = os.Stderr
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	seen := map[string]bool{}
	var list []component
	lines := bufio.NewScanner(bytes.NewReader(b))
	for lines.Scan() {
		path, rest, _ := strings.Cut(lines.Text(), "\t")
		version, dir, _ := strings.Cut(rest, "\t")
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		texts, readErr := licenseFiles(dir)
		if readErr != nil {
			return nil, readErr
		}
		list = append(list, component{Name: path, Version: version, Source: "https://pkg.go.dev/" + path + "@" + version,
			License: recognize(texts), Texts: texts})
	}
	root, err := exec.CommandContext(ctx, "go", "env", "GOROOT", "GOVERSION").Output()
	if err != nil {
		return nil, fmt.Errorf("go env: %w", err)
	}
	dir, version, _ := strings.Cut(strings.TrimSpace(string(root)), "\n")
	texts, err := licenseFiles(dir)
	if err != nil {
		return nil, err
	}
	list = append(list, component{Name: "Go (standard library and runtime)", Version: strings.TrimPrefix(version, "go"),
		Source: "https://go.dev", License: recognize(texts), Texts: texts})
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, nil
}

// npmPackages are the packages of the lock file that are not only for
// development; namesOnly does without node_modules.
func npmPackages(dir string, namesOnly bool) ([]component, error) {
	b, err := os.ReadFile(filepath.Join(dir, "package-lock.json")) //nolint:gosec // the caller's folder
	if err != nil {
		return nil, err
	}
	var lock struct {
		Packages map[string]struct {
			Version  string          `json:"version"`
			License  json.RawMessage `json:"license"`
			Dev      bool            `json:"dev"`
			Link     bool            `json:"link"`
			Optional bool            `json:"optional"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(b, &lock); err != nil {
		return nil, err
	}
	var list []component
	for at, p := range lock.Packages {
		if at == "" || p.Dev || p.Link {
			continue
		}
		name := at[strings.LastIndex(at, "node_modules/")+len("node_modules/"):]
		c := component{Name: name, Version: p.Version, Source: "https://www.npmjs.com/package/" + name + "/v/" + p.Version}
		_ = json.Unmarshal(p.License, &c.License) // an object or nothing: not known, and refused
		if namesOnly {
			list = append(list, c)
			continue
		}
		texts, err := licenseFiles(filepath.Join(dir, filepath.FromSlash(at)))
		if p.Optional && errors.Is(err, os.ErrNotExist) {
			continue // for another system: not in the bundle
		}
		if err != nil {
			return nil, err
		}
		if c.Texts = texts; len(texts) == 0 && accepted[c.License] {
			// Some packages only name it: the name, the author and the address
			// are then all there is to reproduce.
			c.Texts = []string{"The package names its license (" + c.License + ") and carries no text of it: https://spdx.org/licenses/" + c.License + ".html\n"}
		}
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Name != list[j].Name {
			return list[i].Name < list[j].Name
		}
		return list[i].Version < list[j].Version
	})
	return list, nil
}

var licenseName = regexp.MustCompile(`(?i)^(un)?(licen[cs]e|copying|notice|copyright|ofl)([-._].*)?$`)

// licenseFiles are the texts at the top of a package's folder.
func licenseFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var texts []string
	for _, e := range entries {
		if e.IsDir() || !licenseName.MatchString(e.Name()) || strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), ".js") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // a file of a dependency
		if err != nil {
			return nil, err
		}
		texts = append(texts, strings.ReplaceAll(string(b), "\r\n", "\n"))
	}
	return texts, nil
}

// signs are what tells one license from another, looked for in this order in
// its text without spaces and capitals.
var signs = []struct{ id, says, and string }{
	{"MPL-2.0", "mozilla public license version 2.0", ""},
	{"EPL-2.0", "eclipse public license - v 2.0", ""},
	{"EPL-2.0", "eclipse public license v2.0", ""},
	{"EPL-2.0", "eclipse public license v 2.0", ""},
	{"AGPL-3.0", "gnu affero general public license version 3", ""},
	{"GPL-3.0", "gnu general public license version 3", ""},
	{"GPL-2.0", "gnu general public license version 2", ""},
	{"LGPL", "gnu lesser general public license", ""},
	{"SSPL-1.0", "server side public license", ""},
	{"BUSL-1.1", "business source license", ""},
	{"Apache-2.0", "apache license version 2.0", ""},
	{"BSD-3-Clause", "redistribution and use in source and binary forms", "endorse or promote products"},
	{"BSD-2-Clause", "redistribution and use in source and binary forms", ""},
	{"ISC", "permission to use, copy, modify, and/or distribute this software for any purpose with or without fee", ""},
	{"ISC", "permission to use, copy, modify, and distribute this software for any purpose with or without fee", ""},
	{"MIT", "permission is hereby granted, free of charge, to any person obtaining a copy", ""},
	{"OFL-1.1", "sil open font license version 1.1", ""},
	{"Unlicense", "this is free and unencumbered software released into the public domain", ""},
	{"CC0-1.0", "cc0 1.0 universal", ""},
	{"Zlib", "this software is provided 'as-is', without any express or implied warranty", ""},
}

// recognize names the license of a package from its texts, "" when none is
// known. Files in several parts (yaml.v3: MIT and Apache-2.0) name them all.
func recognize(texts []string) string {
	var found []string
	for _, t := range texts {
		flat := strings.ToLower(strings.Join(strings.Fields(strings.NewReplacer(",", ", ", "\"", "", "*", "", "#", "").Replace(t)), " "))
		flat = strings.ReplaceAll(flat, "license, version", "license version")
		had := ""
		for _, s := range signs {
			// The MPL and the EPL name the GPL, as one a user may choose.
			if s.id == had || strings.HasPrefix(s.id, "BSD") && strings.HasPrefix(had, "BSD") ||
				strings.Contains(s.id, "GPL") && strings.HasSuffix(had, "PL-2.0") {
				continue
			}
			if strings.Contains(flat, s.says) && strings.Contains(flat, s.and) {
				had = s.id
				if !contains(found, s.id) {
					found = append(found, s.id)
				}
			}
		}
	}
	sort.Strings(found)
	return strings.Join(found, " AND ")
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// write writes the list, then each text once, under everything it covers.
func write(w *bytes.Buffer, list []component) {
	rule := strings.Repeat("=", 78)
	w.WriteString(`THIRD-PARTY NOTICES

OpenEdge is distributed under the MIT License (LICENSE). It contains the
software of others listed here, each under its own license, reproduced below.
The images also hold the packages of their base systems (Alpine Linux, Debian,
nginx, Python) under the licenses the SBOM of each image lists.

`)
	covered, order := map[string][]string{}, []string(nil)
	for i := range list {
		c := &list[i]
		_, _ = fmt.Fprintf(w, "%s %s\n    %s\n    %s\n", c.Name, c.Version, c.License, c.Source)
		for _, t := range c.Texts {
			t = strings.TrimSpace(t)
			if covered[t] == nil {
				order = append(order, t)
			}
			covered[t] = append(covered[t], strings.TrimSpace(c.Name+" "+c.Version))
		}
	}
	for _, t := range order {
		_, _ = fmt.Fprintf(w, "\n%s\n%s\n%s\n\n%s\n", rule, strings.Join(covered[t], "\n"), rule, t)
	}
}

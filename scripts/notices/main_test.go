package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAcceptable(t *testing.T) {
	for expr, want := range map[string]bool{
		"MIT": true, "(MIT OR Apache-2.0)": true, "MIT AND ISC AND BSD-3-Clause": true, "MIT OR GPL-3.0-only": true,
		"GPL-3.0-only": false, "MIT AND AGPL-3.0": false, "SSPL-1.0": false, "SEE LICENSE IN LICENSE.md": false, "": false,
		"(MIT OR GPL-2.0) AND GPL-2.0": false,
	} {
		if got := acceptable(expr); got != want {
			t.Errorf("%q: %v", expr, got)
		}
	}
}

func TestRecognise(t *testing.T) {
	bsd := "Redistribution and use in source and binary forms, with or without\nmodification, are permitted"
	mit := "Permission is hereby granted, free of charge, to any person\nobtaining a copy of this software"
	for name, c := range map[string]struct {
		texts []string
		want  string
	}{
		"mit":               {[]string{"The MIT License\n\n" + mit}, "MIT"},
		"bsd 2":             {[]string{bsd}, "BSD-2-Clause"},
		"bsd 3":             {[]string{bsd + "\nmay be used to endorse or promote products"}, "BSD-3-Clause"},
		"apache and notice": {[]string{"Apache License\n   Version 2.0, January 2004", "Copyright 2020 X"}, "Apache-2.0"},
		"two in one file":   {[]string{mit + "\n\nLicensed under the Apache License, Version 2.0"}, "Apache-2.0 AND MIT"},
		"epl names the gpl": {[]string{"Eclipse Public License - v 2.0 … GNU General Public License, version 2"}, "EPL-2.0"},
		"gpl":               {[]string{"GNU GENERAL PUBLIC LICENSE\n Version 3, 29 June 2007"}, "GPL-3.0"},
		"agpl":              {[]string{"GNU AFFERO GENERAL PUBLIC LICENSE\n Version 3"}, "AGPL-3.0"},
		"lgpl":              {[]string{"GNU LESSER GENERAL PUBLIC LICENSE\n Version 3"}, "LGPL"},
		"unknown":           {[]string{"All rights reserved."}, ""},
		"nothing":           {nil, ""},
	} {
		if got := recognize(c.texts); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// The interface's packages: those for development only are not shipped, one
// without its folder is an error and not a line less, and a license that is
// not accepted stops everything.
func TestNPM(t *testing.T) {
	dir := t.TempDir()
	put := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("package-lock.json", `{"packages": {
		"": {"name": "ui"},
		"node_modules/a": {"version": "1.0.0", "license": "MIT"},
		"node_modules/a/node_modules/@s/b": {"version": "2.0.0", "license": "ISC"},
		"node_modules/dev": {"version": "3.0.0", "license": "GPL-3.0-only", "dev": true},
		"node_modules/other-system": {"version": "4.0.0", "license": "MIT", "optional": true}}}`)
	if _, err := npmPackages(dir, false); err == nil {
		t.Fatal("without node_modules the texts are missing: nothing may be written")
	}
	names, err := npmPackages(dir, true)
	if err != nil || len(names) != 3 {
		t.Fatalf("names only: %v, %v", names, err)
	}
	put("node_modules/a/LICENSE", "text of a")
	put("node_modules/a/licenser.js", "code")
	put("node_modules/a/node_modules/@s/b/package.json", "{}")
	out := filepath.Join(dir, "out.txt")
	if err = run(false, dir, out, false); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out) //nolint:gosec // written above
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"a 1.0.0\n    MIT\n", "@s/b 2.0.0\n    ISC\n", "text of a", "https://spdx.org/licenses/ISC.html"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("without %q:\n%s", want, b)
		}
	}
	if bytes.Contains(b, []byte("dev 3.0.0")) || bytes.Contains(b, []byte("other-system")) {
		t.Errorf("what is not shipped is listed:\n%s", b)
	}
	put("package-lock.json", `{"packages": {"node_modules/a": {"version": "1.1.0", "license": "AGPL-3.0-only"}}}`)
	if err := run(false, dir, "", true); err == nil || !strings.Contains(err.Error(), "a 1.1.0: AGPL-3.0-only") {
		t.Errorf("a license that is not accepted: %v", err)
	}
}

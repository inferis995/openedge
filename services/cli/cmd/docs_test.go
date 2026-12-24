package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// The skills and the documentation teach the commands and the tools: what
// they say is compared with what there is.

const (
	skillFile    = ".claude/skills/openedge/SKILL.md"
	opsSkillFile = ".claude/skills/openedge-ops/SKILL.md"
)

func repoFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// documents are the skills, the README and what is under docs.
func documents(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..", "..")
	out := map[string]string{skillFile: repoFile(t, skillFile), opsSkillFile: repoFile(t, opsSkillFile), "README.md": repoFile(t, "README.md")}
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out[name] = repoFile(t, name)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTheDocumentsSayHowManyToolsThereAre(t *testing.T) {
	stated := regexp.MustCompile(`(?i)\b(\d{3})\s+(?:\w+\s+)?(tool|tools|operazioni|operations)\b`)
	want, said := len(classicTools()), map[string]int{}
	for name, text := range documents(t) {
		for _, m := range stated.FindAllStringSubmatch(text, -1) {
			said[name]++
			if n, _ := strconv.Atoi(m[1]); n != want {
				t.Errorf("%s says %q: they are %d", name, m[0], want)
			}
		}
	}
	for _, name := range []string{skillFile, "docs/reference/MCP.md"} {
		if said[name] == 0 {
			t.Errorf("%s does not say how many tools there are: this test looks for the wrong words", name)
		}
	}
}

func TestTheSkillNamesEveryTool(t *testing.T) {
	text := repoFile(t, skillFile)
	for _, tool := range classicTools() {
		if !regexp.MustCompile(`\b` + tool.Name + `\b`).MatchString(text) {
			t.Errorf("%s is not in %s", tool.Name, skillFile)
		}
	}
}

// Tools that no longer exist, or never did.
func TestTheDocumentsNameOnlyToolsThatExist(t *testing.T) {
	called := regexp.MustCompile(`openedge\.call\(\s*['"]([a-z0-9_]+)['"]`)
	row := regexp.MustCompile("(?m)^\\| *((?:`[a-z0-9]+(?:_[a-z0-9]+)+`[^|`]*)+)\\|") // the first column of a table
	name := regexp.MustCompile("`([a-z0-9_]+)`")
	verbs := []string{"list_", "get_", "create_", "update_", "delete_", "save_", "import_", "set_", "query_", "analyze_", "export_"}
	for file, text := range documents(t) {
		var names []string
		for _, m := range called.FindAllStringSubmatch(text, -1) {
			names = append(names, m[1])
		}
		if file == skillFile {
			for _, m := range row.FindAllStringSubmatch(text, -1) {
				for _, n := range name.FindAllStringSubmatch(m[1], -1) {
					if slices.ContainsFunc(verbs, func(v string) bool { return strings.HasPrefix(n[1], v) }) {
						names = append(names, n[1])
					}
				}
			}
		}
		for _, n := range names {
			if _, ok := classicTool(n); !ok {
				t.Errorf("%s: there is no tool %s", file, n)
			}
		}
	}
}

// Every line that begins with openedge in a block of commands is a command
// line: its command, its flags and the number of its arguments are right.
func TestTheCommandsInTheDocumentsExist(t *testing.T) {
	checked := 0
	for file, text := range documents(t) {
		for _, line := range commandLines(text) {
			checked++
			if err := checkCommandLine(line); err != nil {
				t.Errorf("%s: %s\n\t%v", file, line, err)
			}
		}
	}
	if checked < 200 {
		t.Errorf("only %d commands found: the extractor is broken", checked)
	}
}

func commandLines(text string) (out []string) {
	inBlock := false
	joined := strings.ReplaceAll(text, "\\\n", " ")
	for _, line := range strings.Split(joined, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") {
			inBlock = !inBlock
			continue
		}
		line = strings.TrimPrefix(line, "$ ")
		if inBlock && strings.HasPrefix(line, "openedge ") {
			out = append(out, line)
		}
	}
	return out
}

func checkCommandLine(line string) error {
	cmd, rest, err := rootCmd.Find(shellWords(line)[1:])
	if err != nil {
		return err
	}
	// The real flags keep what a test sets in them.
	flags := pflag.NewFlagSet(cmd.Name(), pflag.ContinueOnError)
	cmd.InheritedFlags() // merges those of the parents
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		c := *f
		c.Value = &anyValue{kind: f.Value.Type()}
		flags.AddFlag(&c)
	})
	if err := flags.Parse(rest); err != nil {
		return err
	}
	if cmd.HasSubCommands() && !cmd.Runnable() && flags.NArg() == 0 {
		return nil // a group: it prints its help
	}
	if err := cmd.ValidateArgs(flags.Args()); err != nil {
		return err
	}
	var missing error
	flags.VisitAll(func(f *pflag.Flag) {
		if len(f.Annotations[cobra.BashCompOneRequiredFlag]) > 0 && !f.Changed {
			missing = badUsage("--%s is required", f.Name)
		}
	})
	return missing
}

// anyValue takes what a flag of its kind would, and keeps nothing.
type anyValue struct{ kind string }

func (v *anyValue) String() string { return "" }
func (v *anyValue) Type() string   { return v.kind }
func (v *anyValue) Set(s string) error {
	var err error
	switch v.kind {
	case "int", "int64":
		_, err = strconv.ParseInt(s, 10, 64)
	case "float64":
		_, err = strconv.ParseFloat(s, 64)
	case "bool":
		_, err = strconv.ParseBool(s)
	}
	return err
}

// shellWords splits a command line as a shell does, up to a comment, a pipe
// or a redirection. [--what is optional] is read as if it were there.
func shellWords(line string) (out []string) {
	var word strings.Builder
	var quote rune
	open := false
	end := func() {
		if open {
			out = append(out, word.String())
		}
		word.Reset()
		open = false
	}
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			quote, open = r, true
		case r == ' ' || r == '[' || r == ']':
			end()
		case r == '#' && !open, r == '|', r == '>', r == ';', r == '&':
			end()
			return out
		default:
			word.WriteRune(r)
			open = true
		}
	}
	end()
	return out
}

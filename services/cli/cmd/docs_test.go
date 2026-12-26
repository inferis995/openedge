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
	stated := regexp.MustCompile(`(?i)\b(\d{3})\s+(?:(?:MCP|classic)\s+)?tools?\b`)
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
			if err := checkCommandLine(line, true); err != nil {
				t.Errorf("%s: %s\n\t%v", file, line, err)
			}
		}
	}
	if checked < 200 {
		t.Errorf("only %d commands found: the extractor is broken", checked)
	}
}

// commandLines are the command lines of the blocks: a quote may go on over
// several lines.
func commandLines(text string) (out []string) {
	inBlock, open := false, ""
	for _, line := range strings.Split(strings.ReplaceAll(text, "\\\n", " "), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") {
			inBlock, open = !inBlock, ""
			continue
		}
		if open != "" {
			line = open + " " + line
		} else if line = strings.TrimPrefix(line, "$ "); !inBlock || !strings.HasPrefix(line, "openedge ") {
			continue
		}
		if _, closed := shellWords(line); !closed {
			open = line
			continue
		}
		open = ""
		out = append(out, line)
	}
	return out
}

// Commands named in a sentence may be without their arguments, but the
// command and the flags are right.
func TestTheCommandsNamedInTheTextExist(t *testing.T) {
	span := regexp.MustCompile("`(openedge [^`]+)`")
	checked := 0
	for file, text := range documents(t) {
		for _, m := range span.FindAllStringSubmatch(text, -1) {
			checked++
			line := strings.Join(strings.Fields(m[1]), " ")
			if err := checkCommandLine(line, false); err != nil {
				t.Errorf("%s: %s\n\t%v", file, line, err)
			}
		}
	}
	if checked < 50 {
		t.Errorf("only %d commands found: the extractor is broken", checked)
	}
}

var substitution = regexp.MustCompile(`\$\((openedge [^)]*)\)`)

// checkCommandLine checks a line, once for each of its alternatives
// (start|stop); complete: with the arguments and the flags it needs.
func checkCommandLine(line string, complete bool) error {
	// $(openedge tags list --ids): a command of its own, and an id for this one.
	for _, m := range substitution.FindAllStringSubmatch(line, -1) {
		if err := checkCommandLine(m[1], true); err != nil {
			return err
		}
	}
	words, _ := shellWords(substitution.ReplaceAllString(line, "1"))
	most := 1
	for _, w := range words {
		most = max(most, len(strings.Split(w, "|")))
	}
	for i := range most {
		one := make([]string, len(words))
		for j, w := range words {
			choices := strings.Split(w, "|")
			one[j] = choices[i%len(choices)]
		}
		if err := checkCommand(one[1:], complete); err != nil {
			return err
		}
	}
	return nil
}

func checkCommand(words []string, complete bool) error {
	cmd, rest, err := rootCmd.Find(words)
	if err != nil {
		return err
	}
	cmd.InitDefaultHelpFlag()
	cmd.InitDefaultVersionFlag()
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
	if cmd.HasSubCommands() && !cmd.Runnable() {
		if flags.NArg() > 0 {
			return badUsage("%s has no command %q", cmd.CommandPath(), flags.Arg(0))
		}
		return nil // it prints its help
	}
	if !complete {
		return nil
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

// anyValue takes what a flag of its kind would, or a letter for it (--tag N),
// and keeps nothing.
type anyValue struct{ kind string }

func (v *anyValue) String() string { return "" }
func (v *anyValue) Type() string   { return v.kind }
func (v *anyValue) Set(s string) error {
	if len(s) == 1 && s >= "A" && s <= "Z" {
		return nil
	}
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

// How a command line is described: <id>, one word; [file], perhaps one.
var (
	placeholder = regexp.MustCompile(`^<[^<>]+>`)
	optionalArg = regexp.MustCompile(`^\[[^\]-][^\]]*\]`)
)

// shellWords splits a command line as a shell does, up to a comment, a pipe
// or a redirection; closed is false when a quote goes on. <what> is one word,
// [--what is optional] is read as if it were there, [an argument] is not.
func shellWords(line string) (out []string, closed bool) {
	var s wordSplitter
	skip := 0
	for i, r := range line {
		if i < skip || s.quoted(r) {
			continue
		}
		rest := line[i:]
		switch {
		case placeholder.MatchString(rest):
			skip = i + len(placeholder.FindString(rest))
			s.add('1') // where a number is wanted too
		case !s.open && optionalArg.MatchString(rest):
			skip = i + len(optionalArg.FindString(rest))
		case strings.ContainsRune(" []", r):
			s.end()
		case r == '|' && s.open && !strings.HasPrefix(rest, "| "): // start|stop
			s.add(r)
		case r == '#' && !s.open, strings.ContainsRune("|>;&", r):
			s.end()
			return s.words, true
		default:
			s.add(r)
		}
	}
	s.end()
	return s.words, s.quote == 0
}

type wordSplitter struct {
	words []string
	word  strings.Builder
	open  bool // a word has begun, perhaps an empty one ("")
	quote rune
}

func (s *wordSplitter) add(r rune) {
	s.word.WriteRune(r)
	s.open = true
}

// quoted takes a quote, and what is inside one.
func (s *wordSplitter) quoted(r rune) bool {
	switch {
	case s.quote != 0 && r == s.quote:
		s.quote = 0
	case s.quote != 0:
		s.word.WriteRune(r)
	case r == '"' || r == '\'':
		s.quote, s.open = r, true
	default:
		return false
	}
	return true
}

func (s *wordSplitter) end() {
	w := s.word.String()
	forFlag := len(s.words) > 0 && strings.HasPrefix(s.words[len(s.words)-1], "--")
	if s.open && (w != "…" || forFlag) { // otherwise: and so on
		s.words = append(s.words, w)
	}
	s.word.Reset()
	s.open = false
}

package tests

// The skills under skills/ are the language's documentation, so nothing in
// them may go stale. Every ```kelp block of every Markdown file there is
// compiled by the real driver, as written:
//
//	```kelp                  a module on its own, Main.kelp
//	```kelp g/Shop/Cart.kelp the module Shop.Cart of the project g; the blocks
//	                         of one file with the same g are one project
//	```kelp error=E0300      must be rejected, with this code only
//	```kelp from=lib/Lib/X.kelp a piece of that file, word for word; for what
//	                         only the library may write
//
// A project that is not expected to fail is in the canonical layout, its tests
// pass, and it builds when it has a main. Every fence states its language, so
// that no Kelp sample can escape by having none.

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const skillsDir = "../skills"

var skills = []string{"kelp", "kelp-contributing", "kelp-from-go", "kelp-from-haskell", "kelp-wrappers"}

type sample struct {
	name  string // skills/kelp/SKILL.md:12
	code  string // the diagnostic code it must give, "" when it must work
	files map[string]string
	from  string // the file of the repository it is a piece of, if any
}

var (
	errorCode = regexp.MustCompile(`^error=(E\d{4})$`)
	mainFunc  = regexp.MustCompile(`(?m)^main\[`)
)

// samples reads the Kelp blocks of a Markdown file.
func samples(t *testing.T, path, text string) []*sample {
	var out []*sample
	groups := map[string]*sample{}
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		fence := strings.TrimLeft(lines[i], " ")
		if !strings.HasPrefix(fence, "```") {
			continue
		}
		at := fmt.Sprintf("%s:%d", strings.TrimPrefix(path, "../"), i+1)
		indent := len(lines[i]) - len(fence)
		info := strings.Fields(strings.TrimPrefix(fence, "```"))
		var body strings.Builder
		for i++; i < len(lines) && strings.TrimSpace(lines[i]) != "```"; i++ {
			body.WriteString(strings.TrimPrefix(lines[i], strings.Repeat(" ", indent)))
			body.WriteString("\n")
		}
		if i == len(lines) {
			t.Fatalf("%s: the block is never closed", at)
		}
		if len(info) == 0 {
			t.Errorf("%s: the block states no language", at)
			continue
		}
		if info[0] != "kelp" {
			continue
		}
		s := &sample{name: at, files: map[string]string{}}
		group, file := "", "Main.kelp"
		for _, word := range info[1:] {
			if m := errorCode.FindStringSubmatch(word); m != nil {
				s.code = m[1]
			} else if from, ok := strings.CutPrefix(word, "from="); ok {
				s.from = from
			} else if g, f, ok := strings.Cut(word, "/"); ok && strings.HasSuffix(f, ".kelp") {
				group, file = g, f
			} else {
				t.Errorf("%s: unknown word %q after kelp", at, word)
			}
		}
		if group != "" {
			if g := groups[group]; g != nil {
				g.files[file] = body.String()
				continue
			}
			groups[group] = s
		}
		s.files[file] = body.String()
		out = append(out, s)
	}
	return out
}

func TestSkills(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	var found []string
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		found = append(found, e.Name())
	}
	if !slices.Equal(found, skills) {
		t.Fatalf("skills/ holds %v, want %v", found, skills)
	}
	for _, name := range skills {
		head, err := os.ReadFile(filepath.Join(skillsDir, name, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(head), "---\nname: "+name+"\ndescription: ") {
			t.Errorf("%s/SKILL.md must begin with its name and description", name)
		}
	}
	err = filepath.WalkDir(skillsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return err
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, s := range samples(t, path, string(text)) {
			t.Run(s.name, func(t *testing.T) {
				t.Parallel()
				checkSample(t, s)
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func checkSample(t *testing.T, s *sample) {
	if s.from != "" {
		text, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(s.from)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(text), s.files["Main.kelp"]) {
			t.Fatalf("%s does not have this text", s.from)
		}
		return
	}
	proj := t.TempDir()
	write(t, filepath.Join(proj, "go.mod"), "module example.org/skill\n\ngo 1.23\n")
	hasMain := false
	for name, src := range s.files {
		path := filepath.Join(proj, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, path, src)
		hasMain = hasMain || name == "Main.kelp" && mainFunc.MatchString(src)
	}
	must := func(args ...string) {
		t.Helper()
		if r := line(nil, proj, args...); r.exit != 0 {
			t.Fatalf("kelp %s:\n%s%s", strings.Join(args, " "), r.stdout, r.stderr)
		}
	}
	if s.code != "" {
		r := line(nil, proj, "check", "--json", ".")
		var codes []string
		for _, l := range strings.Split(strings.TrimSpace(r.stdout), "\n") {
			var d struct{ Code string }
			if json.Unmarshal([]byte(l), &d) == nil && d.Code != "" {
				codes = append(codes, d.Code)
			}
		}
		if r.exit != 1 || len(codes) == 0 || slices.ContainsFunc(codes, func(c string) bool { return c != s.code }) {
			t.Fatalf("want %s, got exit %d and %v:\n%s%s", s.code, r.exit, codes, r.stdout, r.stderr)
		}
		return
	}
	must("check", ".")
	must("fmt", "--check", ".")
	must("test", ".")
	if hasMain {
		must("build", "-o", filepath.Join(proj, "program"), "Main.kelp")
	}
}

// The wrapper skill names every wrapper library: one that nobody finds is
// written again.
func TestSkillsNameTheWrappers(t *testing.T) {
	text, err := os.ReadFile(filepath.Join(skillsDir, "kelp-wrappers", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob("../lib/Lib/*.kelp")
	if err != nil || len(files) == 0 {
		t.Fatalf("no wrapper libraries: %v", err)
	}
	for _, f := range files {
		if module := "Lib." + strings.TrimSuffix(filepath.Base(f), ".kelp"); !strings.Contains(string(text), "`"+module+"`") {
			t.Errorf("kelp-wrappers/SKILL.md does not mention `%s`", module)
		}
	}
}

// The library reference of the general skill names every module of the
// standard library, and nothing a module does not have, so that it follows the
// library as it grows.
func TestSkillsNameTheLibrary(t *testing.T) {
	text, err := os.ReadFile(filepath.Join(skillsDir, "kelp", "references", "library.md"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob("../std/Std/*.kelp")
	if err != nil || len(files) == 0 {
		t.Fatalf("no standard library: %v", err)
	}
	proj := t.TempDir()
	write(t, filepath.Join(proj, "go.mod"), "module example.org/skill\n\ngo 1.23\n")
	for _, f := range files {
		module := strings.TrimSuffix(filepath.Base(f), ".kelp")
		if !strings.Contains(string(text), "`Std."+module+"`") {
			t.Errorf("library.md does not mention `Std.%s`", module)
			continue
		}
		r := line(nil, proj, "doc", "Std."+module)
		if r.exit != 0 {
			t.Fatalf("kelp doc Std.%s:\n%s", module, r.stderr)
		}
		for _, m := range regexp.MustCompile("`"+module+`\.([a-z]\w*)`).FindAllStringSubmatch(string(text), -1) {
			if !regexp.MustCompile(`(?m)^[^/\n]*\b` + m[1] + `\b`).MatchString(r.stdout) {
				t.Errorf("library.md names %s.%s, which the module does not have", module, m[1])
			}
		}
	}
}

// What an agent reads of the skills it pays for in every later turn, and a page
// longer than the output of a shell is read twice. So what every task needs is in a
// short SKILL.md, and each other page answers a question that a SKILL.md names it by.
func TestSkillsAreShort(t *testing.T) {
	const most, mostReference = 8 * 1024, 10*1024 + 512
	for _, name := range skills {
		dir := filepath.Join(skillsDir, name)
		main, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		if len(main) > most {
			t.Errorf("%s/SKILL.md has %d bytes, more than %d", name, len(main), most)
		}
		pages, _ := filepath.Glob(filepath.Join(dir, "references", "*"))
		for _, page := range pages {
			text, err := os.ReadFile(page)
			if err != nil {
				t.Fatal(err)
			}
			if len(text) > mostReference {
				t.Errorf("%s has %d bytes, more than %d", page, len(text), mostReference)
			}
			if base := filepath.Base(page); !strings.Contains(string(main), "`"+base+"`") && !strings.Contains(string(main), "`references/"+base+"`") {
				t.Errorf("%s/SKILL.md does not name references/%s", name, base)
			}
		}
	}
}

var pageName = regexp.MustCompile("`(?:references/)?([a-z-]+\\.md)`")

// Every page that a skill names exists, in that skill or in the kelp skill.
func TestSkillsNamePagesThatExist(t *testing.T) {
	for _, name := range skills {
		pages, _ := filepath.Glob(filepath.Join(skillsDir, name, "*.md"))
		more, _ := filepath.Glob(filepath.Join(skillsDir, name, "references", "*.md"))
		for _, page := range append(pages, more...) {
			text, err := os.ReadFile(page)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range pageName.FindAllStringSubmatch(string(text), -1) {
				found := false
				for _, in := range []string{name, "kelp", "kelp-wrappers"} {
					_, err := os.Stat(filepath.Join(skillsDir, in, "references", m[1]))
					found = found || err == nil
				}
				if !found {
					t.Errorf("%s names %s, which does not exist", page, m[1])
				}
			}
		}
	}
}

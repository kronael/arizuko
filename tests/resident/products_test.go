package resident

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

var (
	mountedSkill = regexp.MustCompile(`\$CLAUDE_CONFIG_DIR"?/skills/([a-z0-9-]+)((?:/[\w.-]*\w)*)`)
	homeSkill    = regexp.MustCompile(`~/\.claude/skills/([a-z0-9-]+)`)
	useSkill     = regexp.MustCompile(`\(use /?([a-z][a-z0-9-]+)\)`)
	homeWebSlot  = regexp.MustCompile(`(?:~|/home/node)/(public|private)_html`)
)

// TestSkillPathsExistInTheSandbox: runed mounts packaged skills under
// $CLAUDE_CONFIG_DIR and the web slots under /var/lib (runed/README.md
// § Mounts). A command that names the home directory instead finds nothing.
func TestSkillPathsExistInTheSandbox(t *testing.T) {
	skills := map[string]string{}
	dirs, err := filepath.Glob(filepath.Join(root, "packages/*/skills/*"))
	if err != nil {
		t.Fatal(err)
	}
	core, err := filepath.Glob(filepath.Join(root, "ant/skills/*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range append(dirs, core...) {
		skills[filepath.Base(dir)] = dir
	}
	checked := 0
	for _, tree := range []string{"ant/skills", "ant/CLAUDE.md", "packages"} {
		err := filepath.WalkDir(filepath.Join(root, tree), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			body, err := os.ReadFile(path)
			if err != nil || !utf8.Valid(body) {
				return err
			}
			text := string(body)
			for _, m := range homeSkill.FindAllStringSubmatch(text, -1) {
				if skills[m[1]] != "" {
					t.Errorf("%s names %s, but a packaged skill is at $CLAUDE_CONFIG_DIR/skills/%s", path, m[0], m[1])
				}
			}
			if m := homeWebSlot.FindString(text); m != "" {
				t.Errorf("%s names %s, but the web slots are under /var/lib", path, m)
			}
			for _, m := range mountedSkill.FindAllStringSubmatch(text, -1) {
				checked++
				if dir := skills[m[1]]; dir == "" {
					t.Errorf("%s names %s, but no package ships that skill", path, m[0])
				} else if _, err := os.Stat(dir + m[2]); err != nil {
					t.Errorf("%s names %s: %v", path, m[0], err)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked < 20 {
		t.Fatalf("matched only %d mounted skill paths", checked)
	}
}

// TestProductPersonasReachTheAgent: routd renders `summary` on every turn and
// ant sends the whole file as it is, so a persona without a summary, or with a
// placeholder nothing fills in, reaches the model broken.
func TestProductPersonasReachTheAgent(t *testing.T) {
	homes, err := filepath.Glob(filepath.Join(root, "packages/*/group"))
	if err != nil || len(homes) == 0 {
		t.Fatalf("no product group files: %v", err)
	}
	for _, home := range homes {
		body, err := os.ReadFile(filepath.Join(home, "PERSONA.md"))
		if err != nil {
			t.Error(err)
			continue
		}
		var persona struct{ Name, Summary string }
		if err := yaml.Unmarshal([]byte(frontmatter(string(body))), &persona); err != nil || persona.Name == "" || persona.Summary == "" {
			t.Errorf("%s/PERSONA.md needs frontmatter with name and summary (%v)", home, err)
		}
		if strings.Contains(string(body), "{{") {
			t.Errorf("%s/PERSONA.md holds a {{placeholder}} that nothing fills in", home)
		}
	}
}

// TestSkillPointersResolve: a skill sends the agent to another skill or to a
// file of it; one that does not exist is a rule the agent never finds.
func TestSkillPointersResolve(t *testing.T) {
	skills := map[string]string{}
	for _, pattern := range []string{"ant/skills/*", "packages/*/skills/*"} {
		dirs, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, dir := range dirs {
			skills[filepath.Base(dir)] = dir
		}
	}
	checked := 0
	for _, dir := range skills {
		var pages []string
		err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
			if filepath.Ext(path) == ".md" {
				pages = append(pages, path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range pages {
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range useSkill.FindAllStringSubmatch(frontmatter(string(body)), -1) {
				checked++
				if skills[m[1]] == "" {
					t.Errorf("%s says (use %s), and no such skill ships", path, m[1])
				}
			}
			for _, m := range backtick.FindAllStringSubmatch(string(body), -1) {
				token := m[1]
				if strings.ContainsAny(token, "<>~$*") {
					continue
				}
				if skill, page, nested := strings.Cut(token, "/"); nested && mdPath.MatchString(token) && skills[skill] != "" {
					checked++
					_, err := os.Stat(filepath.Join(skills[skill], page))
					_, own := os.Stat(filepath.Join(dir, token))
					if err != nil && own != nil && skill != "specs" { // specs/ is also a directory of the user's repository
						t.Errorf("%s names `%s`, which that skill does not ship", path, token)
					}
				}
			}
		}
	}
	if checked < 60 {
		t.Fatalf("matched only %d pointers", checked)
	}
}

// frontmatter is the block a page opens with; its description names the skill
// for the other case.
func frontmatter(page string) string {
	rest, opened := strings.CutPrefix(page, "---\n")
	front, _, closed := strings.Cut(rest, "\n---\n")
	if !opened || !closed {
		return ""
	}
	return front
}

package stack_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sifatulrabbi/sifatul-stack/cli/stack"
)

const skillBody = "\n# Body\n\n---\nnot front matter: true\n"

func plantSkill(t *testing.T, dir, frontMatter string, files map[string]string) {
	t.Helper()
	write(t, filepath.Join(dir, "SKILL.md"), "---\n"+frontMatter+"---\n"+skillBody)
	for rel, content := range files {
		write(t, filepath.Join(dir, rel), content)
	}
}

func copyOf(root, extra, skill string) string {
	return filepath.Join(root, ".invocation", extra, skill)
}

func TestUserInvocableSkillIsAnEditedCopyThatOnlyTheUserStarts(t *testing.T) {
	s, root := extrasSyncer(t)
	up := filepath.Join(root, "mp", "skills", "tdd")
	plantSkill(t, up, "name: tdd\ndescription: test\n", map[string]string{"refs/notes.md": "notes\n"})
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}

	st := states(run(t, s, stack.Link))

	cp := copyOf(root, "mp", "tdd")
	for _, g := range []string{filepath.Join(s.Layout.Claude, "skills"), s.Layout.AgentsSkills} {
		assertLinksTo(t, filepath.Join(g, "tdd"), cp)
	}
	if st["skill tdd claude"] != "linked" {
		t.Errorf("rows = %v", st)
	}
	if got, want := read(t, filepath.Join(cp, "SKILL.md")), "---\nname: tdd\ndescription: test\ndisable-model-invocation: true\n---\n"+skillBody; got != want {
		t.Errorf("SKILL.md =\n%s\nwant\n%s", got, want)
	}
	if got, want := read(t, filepath.Join(cp, "agents", "openai.yaml")), "policy:\n  allow_implicit_invocation: false\n"; got != want {
		t.Errorf("openai.yaml =\n%s\nwant\n%s", got, want)
	}
	if got := read(t, filepath.Join(cp, "refs", "notes.md")); got != "notes\n" {
		t.Errorf("notes.md = %q", got)
	}
	if _, err := os.Stat(filepath.Join(up, "agents")); err == nil {
		t.Error("link wrote into the extra's clone")
	}
}

func TestAgentInvocableSkillDropsBothSwitchesAndKeepsEverythingElse(t *testing.T) {
	s, root := extrasSyncer(t)
	up := filepath.Join(root, "mp", "skills", "to-spec")
	openai := "interface:\n  display_name: \"To Spec\"\n  short_description: Turn talk into a spec\npolicy:\n  allow_implicit_invocation: false\n"
	plantSkill(t, up, "name: to-spec\ndescription: \"Write a spec: from talk\"\ndisable-model-invocation: true\nargument-hint: <topic>\n", map[string]string{
		"agents/openai.yaml": openai,
		"run.sh":             "#!/bin/sh\n",
	})
	if err := os.Chmod(filepath.Join(up, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"to-spec"}, AgentInvocable: []string{"to-spec"}}}

	run(t, s, stack.Link)

	cp := copyOf(root, "mp", "to-spec")
	assertLinksTo(t, filepath.Join(s.Layout.Claude, "skills", "to-spec"), cp)
	if got, want := read(t, filepath.Join(cp, "SKILL.md")), "---\nname: to-spec\ndescription: \"Write a spec: from talk\"\nargument-hint: <topic>\n---\n"+skillBody; got != want {
		t.Errorf("SKILL.md =\n%s\nwant\n%s", got, want)
	}
	if got, want := read(t, filepath.Join(cp, "agents", "openai.yaml")), "interface:\n  display_name: \"To Spec\"\n  short_description: Turn talk into a spec\n"; got != want {
		t.Errorf("openai.yaml =\n%s\nwant\n%s", got, want)
	}
	if fi, err := os.Stat(filepath.Join(cp, "run.sh")); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("run.sh = %v, %v", fi, err)
	}
	if got := read(t, filepath.Join(up, "agents", "openai.yaml")); got != openai {
		t.Error("link edited the extra's clone")
	}
}

func TestUserInvocableKeepsOtherPolicyKeys(t *testing.T) {
	s, root := extrasSyncer(t)
	plantSkill(t, filepath.Join(root, "mp", "tdd"), "name: tdd\ndescription: test\n", map[string]string{
		"agents/openai.yaml": "interface:\n  display_name: TDD\npolicy:\n  other: 1\n  allow_implicit_invocation: true\n",
	})
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}

	run(t, s, stack.Link)

	if got, want := read(t, filepath.Join(copyOf(root, "mp", "tdd"), "agents", "openai.yaml")), "interface:\n  display_name: TDD\npolicy:\n  other: 1\n  allow_implicit_invocation: false\n"; got != want {
		t.Errorf("openai.yaml =\n%s\nwant\n%s", got, want)
	}
}

func TestAListedSkillThatAlreadyMatchesIsStillCopied(t *testing.T) {
	s, root := extrasSyncer(t)
	up := filepath.Join(root, "mp", "tdd")
	plantSkill(t, up, "name: tdd\ndescription: test\n", nil)
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, AgentInvocable: []string{"tdd"}}}

	run(t, s, stack.Link)

	cp := copyOf(root, "mp", "tdd")
	assertLinksTo(t, filepath.Join(s.Layout.Claude, "skills", "tdd"), cp)
	if read(t, filepath.Join(cp, "SKILL.md")) != read(t, filepath.Join(up, "SKILL.md")) {
		t.Error("the copy differs from an upstream that already matched")
	}
	assertMissing(t, filepath.Join(cp, "agents"))
}

func TestUnlistingASkillRelinksItIntoTheCloneAndDropsItsCopy(t *testing.T) {
	s, root := extrasSyncer(t)
	up := filepath.Join(root, "mp", "tdd")
	plantSkill(t, up, "name: tdd\ndescription: test\n", nil)
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}
	run(t, s, stack.Link)

	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}}}
	run(t, s, stack.Link)

	assertLinksTo(t, filepath.Join(s.Layout.Claude, "skills", "tdd"), up)
	assertMissing(t, copyOf(root, "mp", "tdd"))
}

func TestMovingASkillBetweenListsFlipsIt(t *testing.T) {
	s, root := extrasSyncer(t)
	plantSkill(t, filepath.Join(root, "mp", "tdd"), "name: tdd\ndescription: test\n", nil)
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}
	run(t, s, stack.Link)

	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, AgentInvocable: []string{"tdd"}}}
	run(t, s, stack.Link)

	cp := copyOf(root, "mp", "tdd")
	assertLinksTo(t, filepath.Join(s.Layout.Claude, "skills", "tdd"), cp)
	if got := read(t, filepath.Join(cp, "SKILL.md")); hasLine(got, "disable-model-invocation: true") {
		t.Errorf("SKILL.md still user-only:\n%s", got)
	}
	assertMissing(t, filepath.Join(cp, "agents"))
}

func TestAgentInvocableKeepsAnOpenAIFileItEmptied(t *testing.T) {
	s, root := extrasSyncer(t)
	plantSkill(t, filepath.Join(root, "mp", "tdd"), "name: tdd\ndescription: test\n", map[string]string{
		"agents/openai.yaml": "policy:\n  allow_implicit_invocation: false\n",
	})
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, AgentInvocable: []string{"tdd"}}}

	run(t, s, stack.Link)

	if got := read(t, filepath.Join(copyOf(root, "mp", "tdd"), "agents", "openai.yaml")); got != "" {
		t.Errorf("openai.yaml = %q, want it empty", got)
	}
}

func TestAgentInvocableKeepsEmptyFrontMatterEmpty(t *testing.T) {
	s, root := extrasSyncer(t)
	write(t, filepath.Join(root, "mp", "tdd", "SKILL.md"), "---\n---\nbody\n")
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, AgentInvocable: []string{"tdd"}}}

	run(t, s, stack.Link)

	if got := read(t, filepath.Join(copyOf(root, "mp", "tdd"), "SKILL.md")); got != "---\n---\nbody\n" {
		t.Errorf("SKILL.md = %q", got)
	}
}

func TestUserInvocableKeepsWindowsLineEndings(t *testing.T) {
	s, root := extrasSyncer(t)
	write(t, filepath.Join(root, "mp", "tdd", "SKILL.md"), "---\r\nname: tdd\r\ndescription: test\r\n---\r\nbody\r\n")
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}

	run(t, s, stack.Link)

	if got, want := read(t, filepath.Join(copyOf(root, "mp", "tdd"), "SKILL.md")), "---\r\nname: tdd\r\ndescription: test\r\ndisable-model-invocation: true\r\n---\r\nbody\r\n"; got != want {
		t.Errorf("SKILL.md = %q, want %q", got, want)
	}
}

func TestAListedSkillStillLosesANameClashToTheStack(t *testing.T) {
	s, root := extrasSyncer(t, "tdd")
	plantSkill(t, filepath.Join(root, "mp", "tdd"), "name: tdd\ndescription: test\n", nil)
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}

	bad := failures(run(t, s, stack.Link))

	if !strings.Contains(bad["tdd claude"], "the stack has its own tdd") {
		t.Errorf("failures = %v", bad)
	}
	assertLinksTo(t, filepath.Join(s.Layout.Claude, "skills", "tdd"), filepath.Join(s.Source, "skills", "tdd"))
	assertMissing(t, copyOf(root, "mp", "tdd"))
}

func TestDroppingTheExtraRemovesItsCopies(t *testing.T) {
	s, root := extrasSyncer(t)
	plantSkill(t, filepath.Join(root, "mp", "tdd"), "name: tdd\ndescription: test\n", nil)
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}
	run(t, s, stack.Link)

	s.Extras = nil
	run(t, s, stack.Link)

	assertMissing(t, filepath.Join(s.Layout.Claude, "skills", "tdd"))
	assertMissing(t, filepath.Join(root, ".invocation", "mp"))
}

func TestStatusReportsAMissingOrStaleCopyWithoutWriting(t *testing.T) {
	s, root := extrasSyncer(t)
	up := filepath.Join(root, "mp", "tdd")
	plantSkill(t, up, "name: tdd\ndescription: test\n", nil)
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}

	if st := states(run(t, s, stack.Status)); st["skill tdd claude"] != "missing" {
		t.Errorf("before install = %v", st)
	}
	assertMissing(t, copyOf(root, "mp", "tdd"))

	run(t, s, stack.Link)
	if st := states(run(t, s, stack.Status)); st["skill tdd claude"] != "linked" {
		t.Errorf("after install = %v", st)
	}

	write(t, filepath.Join(up, "extra.md"), "new upstream file\n")
	if st := states(run(t, s, stack.Status)); st["skill tdd claude"] != "stale" || st["skill tdd agents"] != "stale" {
		t.Errorf("after upstream change = %v", st)
	}
	assertMissing(t, filepath.Join(copyOf(root, "mp", "tdd"), "extra.md"))
}

func TestUnlinkRemovesTheEditedCopies(t *testing.T) {
	s, root := extrasSyncer(t)
	up := filepath.Join(root, "mp", "tdd")
	plantSkill(t, up, "name: tdd\ndescription: test\n", nil)
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}
	run(t, s, stack.Link)

	run(t, s, stack.Unlink)

	assertMissing(t, filepath.Join(s.Layout.Claude, "skills", "tdd"))
	assertMissing(t, filepath.Join(root, ".invocation"))
	if read(t, filepath.Join(up, "SKILL.md")) != "---\nname: tdd\ndescription: test\n---\n"+skillBody {
		t.Error("unlink touched the extra's clone")
	}
}

func TestAListedSkillThatCannotBeCopiedFailsAlone(t *testing.T) {
	s, root := extrasSyncer(t)
	plantSkill(t, filepath.Join(root, "mp", "ok"), "name: ok\ndescription: test\n", nil)
	plantSkill(t, filepath.Join(root, "mp", "escapes"), "name: escapes\ndescription: test\n", nil)
	if err := os.Symlink("../ok/SKILL.md", filepath.Join(root, "mp", "escapes", "shared.md")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "mp", "broken", "SKILL.md"), "---\nname: [unclosed\n---\n")
	write(t, filepath.Join(root, "mp", "bare", "SKILL.md"), "# no front matter\n")
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"ok", "escapes", "broken", "bare"}, UserInvocable: []string{"ok", "escapes", "broken", "bare"}}}

	r := run(t, s, stack.Link)
	bad := failures(r)

	for name, want := range map[string]string{
		"escapes": "shared.md links to ../ok/SKILL.md, outside the skill folder",
		"broken":  "extra mp skill broken: SKILL.md",
		"bare":    "extra mp skill bare: SKILL.md: no front matter",
	} {
		if !strings.Contains(bad[name+" claude"], want) {
			t.Errorf("%s failed with %q, want it to say %q", name, bad[name+" claude"], want)
		}
		assertMissing(t, filepath.Join(s.Layout.Claude, "skills", name))
	}
	if len(bad) != 6 {
		t.Errorf("failures = %v", bad)
	}
	assertLinksTo(t, filepath.Join(s.Layout.Claude, "skills", "ok"), copyOf(root, "mp", "ok"))
}

func TestASymlinkInsideTheSkillIsCopiedAsALink(t *testing.T) {
	s, root := extrasSyncer(t)
	up := filepath.Join(root, "mp", "tdd")
	plantSkill(t, up, "name: tdd\ndescription: test\n", map[string]string{"refs/a.md": "a\n"})
	if err := os.Symlink("refs/a.md", filepath.Join(up, "a.md")); err != nil {
		t.Fatal(err)
	}
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}

	run(t, s, stack.Link)

	assertLinksTo(t, filepath.Join(copyOf(root, "mp", "tdd"), "a.md"), "refs/a.md")
}

func TestAListedSkillWhoseSymlinksChainOutsideFailsAlone(t *testing.T) {
	s, root := extrasSyncer(t)
	up := filepath.Join(root, "mp", "tdd")
	plantSkill(t, up, "name: tdd\ndescription: test\n", nil)
	for link, target := range map[string]string{"d": ".", "x": "d/.."} {
		if err := os.Symlink(target, filepath.Join(up, link)); err != nil {
			t.Fatal(err)
		}
	}
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}

	bad := failures(run(t, s, stack.Link))

	if !strings.Contains(bad["tdd claude"], "x links to d/.., outside the skill folder") {
		t.Errorf("failures = %v", bad)
	}
	assertMissing(t, filepath.Join(s.Layout.Claude, "skills", "tdd"))
}

func TestAListedSkillWhoseAgentsFolderIsASymlinkFailsAlone(t *testing.T) {
	s, root := extrasSyncer(t)
	up := filepath.Join(root, "mp", "tdd")
	plantSkill(t, up, "name: tdd\ndescription: test\n", map[string]string{"shared/openai.yaml": "interface: {}\n"})
	if err := os.Symlink("shared", filepath.Join(up, "agents")); err != nil {
		t.Fatal(err)
	}
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}

	bad := failures(run(t, s, stack.Link))

	if !strings.Contains(bad["tdd claude"], "agents is not a folder") {
		t.Errorf("failures = %v", bad)
	}
}

func TestUserInvocableTreatsANullOpenAIFileAsEmpty(t *testing.T) {
	s, root := extrasSyncer(t)
	plantSkill(t, filepath.Join(root, "mp", "tdd"), "name: tdd\ndescription: test\n", map[string]string{"agents/openai.yaml": "~\n"})
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}

	if bad := failures(run(t, s, stack.Link)); len(bad) != 0 {
		t.Fatalf("failures = %v", bad)
	}
	if got, want := read(t, filepath.Join(copyOf(root, "mp", "tdd"), "agents", "openai.yaml")), "policy:\n  allow_implicit_invocation: false\n"; got != want {
		t.Errorf("openai.yaml = %q, want %q", got, want)
	}
}

func TestStatusReportsALinkStillIntoTheCloneAfterListingASkill(t *testing.T) {
	s, root := extrasSyncer(t)
	plantSkill(t, filepath.Join(root, "mp", "tdd"), "name: tdd\ndescription: test\n", nil)
	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}}}
	run(t, s, stack.Link)

	s.Extras = []stack.Extra{{Name: "mp", Skills: []string{"tdd"}, UserInvocable: []string{"tdd"}}}

	if st := states(run(t, s, stack.Status)); st["skill tdd claude"] != "missing" {
		t.Errorf("status = %v", st)
	}
}

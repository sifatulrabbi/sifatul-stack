package stack

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const InvocationDir = ".invocation"

type invocation int

const (
	upstream invocation = iota
	byAgent
	byUserOnly
)

func (x Extra) invocation(skill string) invocation {
	switch {
	case slices.Contains(x.AgentInvocable, skill):
		return byAgent
	case slices.Contains(x.UserInvocable, skill):
		return byUserOnly
	default:
		return upstream
	}
}

func (s Syncer) copiesDir() string { return filepath.Join(s.ExtrasDir, InvocationDir) }

func (s Syncer) copyDir(extra, skill string) string {
	return filepath.Join(s.copiesDir(), extra, skill)
}

type treeEntry struct {
	dir  bool
	perm fs.FileMode
	data string
	link string
}

type tree map[string]treeEntry

func readTree(root string) (tree, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	out := tree{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		key := filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			out[key] = treeEntry{dir: true}
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if escapes(key, target) || resolvesOutside(realRoot, p) {
				return fmt.Errorf("%s links to %s, outside the skill folder", key, target)
			}
			out[key] = treeEntry{link: target}
		case info.Mode().IsRegular():
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out[key] = treeEntry{perm: info.Mode().Perm(), data: string(data)}
		default:
			return fmt.Errorf("%s is not a file, folder, or symlink", key)
		}
		return nil
	})
	return out, err
}

func resolvesOutside(realRoot, p string) bool {
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(realRoot, resolved)
	return err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func escapes(key, target string) bool {
	if filepath.IsAbs(target) {
		return true
	}
	joined := path.Join(path.Dir(key), filepath.ToSlash(target))
	return joined == ".." || strings.HasPrefix(joined, "../")
}

func (t tree) write(root string) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(t)) {
		e, dst := t[key], filepath.Join(root, filepath.FromSlash(key))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		var err error
		switch {
		case e.dir:
			err = os.MkdirAll(dst, 0o755)
		case e.link != "":
			err = os.Symlink(e.link, dst)
		default:
			if err = os.WriteFile(dst, []byte(e.data), e.perm); err == nil {
				err = os.Chmod(dst, e.perm)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

const (
	skillFile  = "SKILL.md"
	openAIFile = "agents/openai.yaml"
)

func buildCopy(src string, how invocation) (tree, error) {
	t, err := readTree(src)
	if err != nil {
		return nil, err
	}
	skill, ok := t[skillFile]
	if !ok || skill.dir || skill.link != "" {
		return nil, fmt.Errorf("%s is not a regular file", skillFile)
	}
	edited, err := editFrontMatter(skill.data, how)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", skillFile, err)
	}
	skill.data = edited
	t[skillFile] = skill

	if dir, ok := t[path.Dir(openAIFile)]; ok && !dir.dir {
		return nil, fmt.Errorf("%s is not a folder", path.Dir(openAIFile))
	}
	codex, present := t[openAIFile]
	if present && (codex.dir || codex.link != "") {
		return nil, fmt.Errorf("%s is not a regular file", openAIFile)
	}
	if !present && how == byAgent {
		return t, nil
	}
	if !present {
		codex = treeEntry{perm: 0o644}
		if _, ok := t[path.Dir(openAIFile)]; !ok {
			t[path.Dir(openAIFile)] = treeEntry{dir: true}
		}
	}
	if codex.data, err = editCodexPolicy(codex.data, how); err != nil {
		return nil, fmt.Errorf("%s: %w", openAIFile, err)
	}
	t[openAIFile] = codex
	return t, nil
}

func editFrontMatter(raw string, how invocation) (string, error) {
	lines := strings.SplitAfter(raw, "\n")
	if strings.TrimRight(lines[0], "\r\n") != "---" {
		return "", errors.New("no front matter")
	}
	end := slices.IndexFunc(lines[1:], func(l string) bool { return strings.TrimRight(l, "\r\n") == "---" })
	if end < 0 {
		return "", errors.New("front matter is never closed")
	}
	end++
	front, err := editYAML(strings.Join(lines[1:end], ""), func(root *yaml.Node) error {
		if how == byUserOnly {
			setKey(root, "disable-model-invocation", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
		} else {
			deleteKey(root, "disable-model-invocation")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(lines[0], "\r\n") {
		front = strings.ReplaceAll(front, "\n", "\r\n")
	}
	return lines[0] + front + strings.Join(lines[end:], ""), nil
}

func editCodexPolicy(raw string, how invocation) (string, error) {
	return editYAML(raw, func(root *yaml.Node) error {
		policy := valueOf(root, "policy")
		if policy != nil && policy.Kind != yaml.MappingNode {
			return errors.New("policy is not a map")
		}
		if how == byUserOnly {
			if policy == nil {
				policy = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				setKey(root, "policy", policy)
			}
			setKey(policy, "allow_implicit_invocation", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "false"})
			return nil
		}
		if policy != nil {
			deleteKey(policy, "allow_implicit_invocation")
			if len(policy.Content) == 0 {
				deleteKey(root, "policy")
			}
		}
		return nil
	})
}

func editYAML(raw string, edit func(root *yaml.Node) error) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return "", err
	}
	if doc.Kind == 0 || doc.Content[0].Tag == "!!null" {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return "", errors.New("not a map")
	}
	if err := edit(root); err != nil {
		return "", err
	}
	if len(root.Content) == 0 {
		return "", nil
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func keyIndex(m *yaml.Node, key string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func valueOf(m *yaml.Node, key string) *yaml.Node {
	if i := keyIndex(m, key); i >= 0 {
		return m.Content[i+1]
	}
	return nil
}

func setKey(m *yaml.Node, key string, value *yaml.Node) {
	if i := keyIndex(m, key); i >= 0 {
		m.Content[i+1] = value
		return
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}

func deleteKey(m *yaml.Node, key string) {
	if i := keyIndex(m, key); i >= 0 {
		m.Content = slices.Delete(m.Content, i, i+2)
	}
}

func (s Syncer) syncCopies(mode Mode, links []skillLink) error {
	if s.ExtrasDir == "" {
		return nil
	}
	if mode == Status {
		for i, l := range links {
			if l.err == nil && l.edited != nil {
				links[i].drift = copyDrift(l)
			}
		}
		return nil
	}
	if err := os.RemoveAll(s.copiesDir()); err != nil || mode != Link {
		return err
	}
	for i, l := range links {
		if l.err != nil || l.edited == nil {
			continue
		}
		if err := l.edited.write(l.src); err != nil {
			links[i].err = fmt.Errorf("writing the edited copy of %s: %w", l.name, err)
		}
	}
	return nil
}

func copyDrift(l skillLink) State {
	got, err := readTree(l.src)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Missing
	case err != nil || !maps.Equal(got, l.edited):
		return Stale
	default:
		return ""
	}
}

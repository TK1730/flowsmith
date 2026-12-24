package spec

import (
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var skillDirs = []string{".agents/skills", ".claude/skills"}

// ほかの人が書いた SKILL.md には、YAML としては正しくない説明文がよくある。
// 要るのは name だけなので、その行だけを読む。
var skillName = regexp.MustCompile(`(?m)^name:[ \t]*(.+?)[ \t]*$`)

// Skills は、リポジトリにあるスキル。
type Skills struct {
	names map[string]bool
	// SKILL.md の name と違うディレクトリ名。書き間違いを知らせるのに使う。
	nameByDir map[string]string
}

// LoadSkills は、リポジトリにあるスキルを探す。
func LoadSkills(root string) (Skills, error) {
	skills := Skills{names: map[string]bool{}, nameByDir: map[string]string{}}
	for _, dir := range skillDirs {
		base := filepath.Join(root, filepath.FromSlash(dir))
		files, err := names(base, "*/SKILL.md")
		if err != nil {
			return skills, err
		}
		for _, file := range files {
			// スキルのファイル自体の不備は flowsmith の検査の対象ではないので、報告しない。
			text, ok, err := readText(filepath.Join(base, filepath.FromSlash(file)), &reporter{})
			if err != nil {
				return skills, err
			}
			if !ok {
				continue
			}
			front, _, _ := splitFrontMatter(text)
			if m := skillName.FindStringSubmatch(front); m != nil {
				name := strings.Trim(m[1], `"'`)
				skills.names[name] = true
				skills.nameByDir[path.Dir(file)] = name
			}
		}
	}
	return skills, nil
}

// Has は、その name のスキルがあるかを返す。
func (s Skills) Has(name string) bool { return s.names[name] }

// NameInDir は、dir という名前のディレクトリにあるスキルの name を返す。
func (s Skills) NameInDir(dir string) (string, bool) {
	name, ok := s.nameByDir[dir]
	return name, ok
}

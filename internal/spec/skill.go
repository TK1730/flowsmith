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
	files map[string][]string // name ごとの SKILL.md（ルートからのパス）
	// SKILL.md の name と違うディレクトリ名。書き間違いを知らせるのに使う。
	nameByDir map[string]string
}

// LoadSkills は、リポジトリにあるスキルを探す。
func LoadSkills(root string) (Skills, error) {
	skills := Skills{files: map[string][]string{}, nameByDir: map[string]string{}}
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
				skills.files[name] = append(skills.files[name], path.Join(dir, file))
				skills.nameByDir[path.Dir(file)] = name
			}
		}
	}
	return skills, nil
}

// Has は、その name のスキルがあるかを返す。
func (s Skills) Has(name string) bool { return len(s.files[name]) > 0 }

// Files は、その name のスキルの SKILL.md を、ルートからのパスで返す。
// 同じスキルが .agents/skills と .claude/skills の両方にあれば、両方を返す。
func (s Skills) Files(name string) []string { return s.files[name] }

// NameInDir は、dir という名前のディレクトリにあるスキルの name を返す。
func (s Skills) NameInDir(dir string) (string, bool) {
	name, ok := s.nameByDir[dir]
	return name, ok
}

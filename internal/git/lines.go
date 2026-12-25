package git

import (
	"context"
	"regexp"
	"strconv"
	"strings"
)

// RemovedLine は、消されたか書き換えられた行。
type RemovedLine struct {
	File  string
	Line  int // 変わる前の行番号
	Text  string
	Added bool   // base より後に足された行か
	Owner string // 足したコミットの Behavior: の値。なければ空
}

// RemovedLines は、accepted から tree までに消されたか書き換えられた行を、
// どのコミットで足された行かと一緒に返す。match に当たるファイルだけを見る。
func (r Repo) RemovedLines(ctx context.Context, base, accepted, tree string, match func(file string) bool) ([]RemovedLine, error) {
	// 足されただけのファイルには、消された行がない。
	out, err := r.diff(ctx, "--name-only", "-z", "--diff-filter=a", accepted, tree)
	if err != nil {
		return nil, err
	}
	var all []RemovedLine
	owners := map[string]string{}
	for _, file := range fields(out) {
		if !match(file) {
			continue
		}
		patch, err := r.diff(ctx, "--unified=0", "--text", accepted, tree, "--", ":(top,literal)"+file)
		if err != nil {
			return nil, err
		}
		removed := removedLines(patch)
		if len(removed) == 0 {
			continue
		}
		var commits map[int]string
		if base != accepted {
			if len(owners) == 0 {
				if owners, err = r.owners(ctx, base, accepted); err != nil {
					return nil, err
				}
			}
			if commits, err = r.blame(ctx, base, accepted, file); err != nil {
				return nil, err
			}
		}
		for _, line := range removed {
			line.File = file
			line.Owner, line.Added = owners[commits[line.Line]]
			all = append(all, line)
		}
	}
	return all, nil
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+\d+(?:,\d+)? @@`)

// removedLines は、文脈なしの差分から、消えた行を取り出す。
// 同じ塊の中に同じ行が足されていれば、消えたとは数えない。
// 末尾に改行のないファイルへ行を足しただけでも、差分では最後の行が消えて足されるため。
func removedLines(patch string) []RemovedLine {
	var all, hunk []RemovedLine
	var added []string
	flush := func() {
		rest := added
		for _, line := range hunk {
			kept := false
			for i, text := range rest {
				if text == line.Text {
					rest, kept = rest[i+1:], true
					break
				}
			}
			if !kept {
				all = append(all, line)
			}
		}
		hunk, added = nil, nil
	}
	next, inHunk := 0, false
	for text := range strings.Lines(patch) {
		text = strings.TrimSuffix(text, "\n")
		if m := hunkHeader.FindStringSubmatch(text); m != nil {
			flush()
			next, _ = strconv.Atoi(m[1])
			inHunk = true
			continue
		}
		if !inHunk || text == "" {
			continue
		}
		switch text[0] {
		case '-':
			hunk = append(hunk, RemovedLine{Line: next, Text: text[1:]})
			next++
		case '+':
			added = append(added, text[1:])
		}
	}
	flush()
	return all
}

func (r Repo) owners(ctx context.Context, base, accepted string) (map[string]string, error) {
	out, err := r.run(ctx, nil, "", "log", "--format=%H%x09%(trailers:key="+BehaviorTrailer+",valueonly,separator=%x2C)", base+".."+accepted)
	if err != nil {
		return nil, err
	}
	owners := map[string]string{}
	for line := range strings.Lines(out) {
		hash, owner, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "\t")
		owners[hash] = owner
	}
	return owners, nil
}

var blameHeader = regexp.MustCompile(`^([0-9a-f]{40,64}) \d+ (\d+)(?: \d+)?$`)

// blame は、行番号ごとに、その行を足したコミットを返す。
// base までに足された行には base の側のコミットが入り、owners には載っていない。
func (r Repo) blame(ctx context.Context, base, accepted, file string) (map[int]string, error) {
	out, err := r.run(ctx, nil, "", "blame", "--porcelain", base+".."+accepted, "--", file)
	if err != nil {
		return nil, err
	}
	commits := map[int]string{}
	for line := range strings.Lines(out) {
		if m := blameHeader.FindStringSubmatch(strings.TrimRight(line, "\r\n")); m != nil {
			n, _ := strconv.Atoi(m[2])
			commits[n] = m[1]
		}
	}
	return commits, nil
}

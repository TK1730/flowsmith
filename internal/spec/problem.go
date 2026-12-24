// Package spec は、設定ファイル、手順書、役の定義、スキルを読み、書き方の不備を集める。
//
// 不備は 1 つ見つけても止まらず、最後まで読んで Problem として全部返す。
// error を返すのは、ファイルを開けないなど、読むこと自体ができなかったときだけ。
package spec

import (
	"cmp"
	"fmt"
	"slices"
)

// Problem は、人が書いたファイルに見つかった不備 1 件。
type Problem struct {
	File    string // リポジトリのルートからのパス（区切りは /）
	Line    int    // 1 から数えた行
	Message string
}

func (p Problem) String() string {
	return fmt.Sprintf("%s:%d: %s", p.File, p.Line, p.Message)
}

// SortProblems は、ファイル名と行の順に並べ、同じ不備の重なりを除く。
func SortProblems(problems []Problem) []Problem {
	slices.SortFunc(problems, func(a, b Problem) int {
		return cmp.Or(
			cmp.Compare(a.File, b.File),
			cmp.Compare(a.Line, b.Line),
			cmp.Compare(a.Message, b.Message),
		)
	})
	return slices.Compact(problems)
}

// reporter は、1 つのファイルの不備を集める。
type reporter struct {
	file     string
	problems []Problem
}

func (r *reporter) add(line int, format string, args ...any) {
	r.problems = append(r.problems, Problem{File: r.file, Line: line, Message: fmt.Sprintf(format, args...)})
}

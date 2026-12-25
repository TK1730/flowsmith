// Package agent は、役の定義のとおりに coding agent の CLI を 1 回起動し、記録を読む。
package agent

import (
	"context"
	"fmt"

	"github.com/TK1730/flowsmith/internal/spec"
)

// Request は、1 回の起動に渡すもの。
type Request struct {
	Worker    spec.Worker
	Prompt    string
	Dir       string // 動かす場所（作業ツリー）
	RecordDir string // 記録を置く場所。エージェントもここを読める
}

// Result は、1 回の起動の結果。
type Result struct {
	CostUSD   float64
	Text      string     // 最後の文
	Limit     string     // 予算や時間の上限で終わったときの説明
	Findings  *[]Finding // レビュー役の指摘。読み取れなければ nil
	ReadFiles []string   // Read で開けたファイル
	Skills    []string   // Skill で開けたスキル
	Denied    []string   // 許可がなくて断られた操作
}

// Runner は、エージェントを動かすもの。
// error を返すのは、やり直しても直らない失敗（CLI がない、サインインしていないなど）のとき。
type Runner interface {
	Run(ctx context.Context, request Request) (Result, error)
}

// 指摘の重さ。
const (
	Important   = "important"    // 直すまで先へ進めない
	Nit         = "nit"          // 小さな直し
	PreExisting = "pre-existing" // もとからある問題
)

// Finding は、指摘 1 件。
type Finding struct {
	Severity string  `json:"severity"`
	Behavior *string `json:"behavior"` // 関わる振る舞いの id。1 つに絞れなければ nil
	File     *string `json:"file"`
	Line     *int    `json:"line"`
	Reason   string  `json:"reason"`
}

func (f Finding) String() string {
	where := ""
	if f.File != nil {
		where = *f.File
		if f.Line != nil {
			where += fmt.Sprintf(":%d", *f.Line)
		}
		where += ": "
	}
	return where + f.Reason
}

const findingsSchema = `{"type":"object","properties":{"findings":{"type":"array","items":{"type":"object","properties":{` +
	`"severity":{"type":"string","enum":["important","nit","pre-existing"]},` +
	`"behavior":{"type":["string","null"]},` +
	`"file":{"type":["string","null"]},` +
	`"line":{"type":["integer","null"]},` +
	`"reason":{"type":"string"}},` +
	`"required":["severity","behavior","file","line","reason"],"additionalProperties":false}}},` +
	`"required":["findings"],"additionalProperties":false}`

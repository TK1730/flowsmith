package run

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"github.com/TK1730/flowsmith/internal/spec"
)

// 段階の状態。
const (
	pending = "pending" // まだ
	running = "running" // 動いている
	waiting = "waiting" // 人の承認を待っている
	passed  = "passed"  // 合格
	failed  = "failed"  // 不合格
)

// progress は、作業のブランチにコミットする進み具合。
type progress struct {
	Plan      string                 `json:"plan"`
	Flow      string                 `json:"flow"`
	Request   string                 `json:"request"`
	Base      string                 `json:"base"`
	Branch    string                 `json:"branch"`
	Approval  *approval              `json:"approval"`
	Accepted  string                 `json:"accepted"` // テストの固定を確かめ終えたコミット
	Attempt   int                    `json:"attempt"`
	Stages    ordered[string]        `json:"stages"`
	Behaviors ordered[behaviorState] `json:"behaviors"`
	Runs      []string               `json:"runs"`
}

// approval は、人が承認した計画。
type approval struct {
	Stage string `json:"stage"` // 承認した段階。人が先に承認していた計画なら空
	Hash  string `json:"hash"`
	// Checked は、実装の前に完了条件を動かした結果を、人が見たか、見せるものがなかったこと。
	Checked bool `json:"checked"`
}

type behaviorState struct {
	Passed    bool       `json:"passed"`
	CheckedAt *time.Time `json:"checkedAt"`
	Attempts  int        `json:"attempts"`
	Commits   []string   `json:"commits"`
	Hash      string     `json:"hash"` // 計画に書かれた中身。計画を直したときに、変わったものを見分ける
}

func (p *progress) encode() ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	err := encoder.Encode(p)
	return out.Bytes(), err
}

// syncStages は、手順書にある段階だけを、手順書の順に並べ直す。
func (p *progress) syncStages(flow spec.Flow) {
	var stages ordered[string]
	for _, stage := range flow.Stages {
		status, ok := p.Stages.get(stage.Name)
		if !ok {
			status = pending
		}
		stages.set(stage.Name, status)
	}
	p.Stages = stages
}

// syncBehaviors は、計画にある振る舞いに合わせる。中身が変わっていない振る舞いの結果は残す。
func (p *progress) syncBehaviors(plan spec.Plan) error {
	var behaviors ordered[behaviorState]
	for _, b := range plan.Behaviors {
		hash, err := behaviorHash(b)
		if err != nil {
			return err
		}
		state, ok := p.Behaviors.get(b.ID)
		if !ok || state.Hash != hash {
			state = behaviorState{Attempts: state.Attempts, Commits: state.Commits, Hash: hash}
		}
		if state.Commits == nil {
			state.Commits = []string{}
		}
		behaviors.set(b.ID, state)
	}
	p.Behaviors = behaviors
	return nil
}

func behaviorHash(b spec.Behavior) (string, error) {
	text, err := json.Marshal(b)
	return spec.Hash(text), err
}

// update は、振る舞い 1 つの状態を書き換える。計画にない id なら何もしない。
func (p *progress) update(id string, change func(*behaviorState)) {
	if state, ok := p.Behaviors.get(id); ok {
		change(&state)
		p.Behaviors.set(id, state)
	}
}

// ordered は、書いた順を保つ JSON のオブジェクト。人や AI が上から順に読めるようにする。
type ordered[V any] struct {
	keys   []string
	values map[string]V
}

func (o *ordered[V]) get(key string) (V, bool) {
	v, ok := o.values[key]
	return v, ok
}

func (o *ordered[V]) set(key string, value V) {
	if o.values == nil {
		o.values = map[string]V{}
	}
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

// MarshalJSON は、書いた順に並べる。
func (o ordered[V]) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			out.WriteByte(',')
		}
		k, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		v, err := json.Marshal(o.values[key])
		if err != nil {
			return nil, err
		}
		out.Write(k)
		out.WriteByte(':')
		out.Write(v)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// UnmarshalJSON は、書かれた順に読む。
func (o *ordered[V]) UnmarshalJSON(data []byte) error {
	*o = ordered[V]{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token == nil {
		return nil
	}
	if token != json.Delim('{') {
		return fmt.Errorf("オブジェクトではありません: %v", token)
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return err
		}
		var value V
		if err := decoder.Decode(&value); err != nil {
			return err
		}
		o.set(fmt.Sprint(key), value)
	}
	return nil
}

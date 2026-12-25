package spec

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// 計画の status。
const (
	PlanDraft    = "draft"
	PlanApproved = "approved"
)

// AllBehaviors は、特定の振る舞いではなく全体にかかわる作業を表す、振る舞いの id の代わり。
const AllBehaviors = "all"

// Plan は、計画のファイルの中の JSON。
type Plan struct {
	Title       string       `json:"title"`
	Status      string       `json:"status"`
	Behaviors   []Behavior   `json:"behaviors"`
	Checks      []Check      `json:"checks"`
	TestChanges []FileChange `json:"testChanges"`
	// SettingChanges は、エージェントの設定など、守っている場所のうち変えてよいファイル。
	SettingChanges []FileChange `json:"settingChanges"`
}

// Behavior は、期待する振る舞い 1 つ。
type Behavior struct {
	ID       string  `json:"id"`
	Behavior string  `json:"behavior"`
	Checks   []Check `json:"checks"`
}

// Check は、完了条件のコマンド 1 つ。
type Check struct {
	Kind     string `json:"kind"` // どの種類のテストか
	Run      string `json:"run"`
	Why      string `json:"why"`
	MustFail string `json:"mustFail"` // わざと壊した版を確かめるコマンド。成功したら不合格
}

// FileChange は、ふだんは変えられないファイルのうち、変えてよいもの。
type FileChange struct {
	File string `json:"file"`
	Why  string `json:"why"`
}

// 動かし方が変わるテストの種類。
const (
	KindE2E      = "e2e"      // 遅いので、受け持った振る舞いと verify のときだけ動かす
	KindProperty = "property" // 入力を自動生成するテスト
	KindModel    = "model"    // TLA+ などのモデル検査
	KindProof    = "proof"    // Lean の証明
)

var (
	checkKinds = []string{"unit", "integration", KindE2E, KindProperty, KindModel, KindProof}

	planID     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	planBlock  = regexp.MustCompile("(?ms)^```json[ \t]*\n(.*?)^```[ \t]*$")
	planStatus = regexp.MustCompile(`("status"\s*:\s*)"[^"]*"`)
)

// ValidPlanID は、計画の id（ファイル名とブランチ名に使う）に使える名前かを返す。
func ValidPlanID(id string) bool { return planID.MatchString(id) }

// PlanFile は、計画のファイルの、ルートからのパスを返す。
func (c Config) PlanFile(id string) string { return path.Join(c.Plans, id+".md") }

// ProgressFile は、進み具合のファイルの、ルートからのパスを返す。
func (c Config) ProgressFile(id string) string { return path.Join(c.Progress, id+".json") }

// Hash は、中身のハッシュを返す。改行の違いは無視する。
func Hash(text []byte) string {
	sum := sha256.Sum256(bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ParsePlan は計画を読む。error には、見つけた不備が全部入る。
func ParsePlan(text []byte) (Plan, error) {
	var plan Plan
	blocks := planBlock.FindAllSubmatch(bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n")), -1)
	if len(blocks) != 1 {
		return plan, fmt.Errorf("計画には、```json のブロックがちょうど 1 つ要ります（今は %d）", len(blocks))
	}
	decoder := json.NewDecoder(bytes.NewReader(blocks[0][1]))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&plan); err != nil {
		return plan, fmt.Errorf("計画の JSON を読めません: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return plan, errors.New("計画の JSON のあとに、余分なものがあります")
	}
	return plan, plan.validate()
}

func (p Plan) validate() error {
	var problems []error
	add := func(format string, args ...any) { problems = append(problems, fmt.Errorf(format, args...)) }
	need := func(where, value string) {
		if strings.TrimSpace(value) == "" {
			add("%s がありません", where)
		}
	}

	need("title", p.Title)
	if p.Status != PlanDraft && p.Status != PlanApproved {
		add("status に書けるのは %s か %s です: %q", PlanDraft, PlanApproved, p.Status)
	}
	if len(p.Behaviors) == 0 {
		add("behaviors が空です")
	}
	var ids []string
	for i, b := range p.Behaviors {
		where := fmt.Sprintf("behaviors[%d]", i)
		// Windows では大文字と小文字だけ違うファイル名が重なるので、区別しない。
		id := strings.ToLower(b.ID)
		switch {
		case !planID.MatchString(b.ID) || id == AllBehaviors:
			add("%s の id に使えない名前です: %q（半角の英数字と - と _。%s は使えない）", where, b.ID, AllBehaviors)
		case slices.Contains(ids, id):
			add("%s の id が重なっています: %s", where, b.ID)
		}
		ids = append(ids, id)
		need(where+" の behavior", b.Behavior)
		if len(b.Checks) == 0 {
			add("%s の checks が空です", where)
		}
		for j, c := range b.Checks {
			at := fmt.Sprintf("%s の checks[%d]", where, j)
			need(at+" の kind", c.Kind)
			c.validate(at, add)
		}
		has := func(kind string) bool {
			return slices.ContainsFunc(b.Checks, func(c Check) bool { return c.Kind == kind })
		}
		if has(KindProof) && !has(KindProperty) {
			add("%s には proof があるので、本物のコードを確かめる property も要ります", where)
		}
	}
	for i, c := range p.Checks {
		at := fmt.Sprintf("checks[%d]", i)
		need(at+" の why", c.Why)
		c.validate(at, add)
	}
	allowed := func(key string, list []FileChange) {
		for i, c := range list {
			at := fmt.Sprintf("%s[%d]", key, i)
			need(at+" の file", c.File)
			need(at+" の why", c.Why)
		}
	}
	allowed("testChanges", p.TestChanges)
	allowed("settingChanges", p.SettingChanges)
	return errors.Join(problems...)
}

func (c Check) validate(at string, add func(string, ...any)) {
	missing := func(value string) bool { return strings.TrimSpace(value) == "" }
	if missing(c.Run) {
		add("%s の run がありません", at)
	}
	if c.Kind != "" && !slices.Contains(checkKinds, c.Kind) {
		add("%s の kind に書けない値です: %s（書けるのは %s）", at, c.Kind, strings.Join(checkKinds, "、"))
		return
	}
	formal := c.Kind == KindModel || c.Kind == KindProof
	switch {
	case formal && missing(c.Why):
		add("%s の %s には why が要ります", at, c.Kind)
	case formal && missing(c.MustFail):
		add("%s の %s には mustFail が要ります", at, c.Kind)
	case !formal && c.MustFail != "":
		add("%s の mustFail は、model と proof だけに書けます", at)
	}
}

// Uses は、その種類のテストが計画にあるかを返す。
func (p Plan) Uses(kind string) bool {
	has := func(c Check) bool { return c.Kind == kind }
	return slices.ContainsFunc(p.Checks, has) ||
		slices.ContainsFunc(p.Behaviors, func(b Behavior) bool { return slices.ContainsFunc(b.Checks, has) })
}

// Behavior は、id の振る舞いを返す。
func (p Plan) Behavior(id string) (Behavior, bool) {
	for _, b := range p.Behaviors {
		if b.ID == id {
			return b, true
		}
	}
	return Behavior{}, false
}

// AllowsTestChange は、もとからあるテスト file を直してよいと書いてあるかを返す。
func (p Plan) AllowsTestChange(file string) bool {
	return allows(p.TestChanges, file)
}

// AllowsSettingChange は、守っている場所の file を変えてよいと書いてあるかを返す。
func (p Plan) AllowsSettingChange(file string) bool {
	return allows(p.SettingChanges, file)
}

func allows(list []FileChange, file string) bool {
	return slices.ContainsFunc(list, func(c FileChange) bool {
		return path.Clean(filepath.ToSlash(c.File)) == file
	})
}

// ApprovePlan は、計画の status を approved に書き換えた中身を返す。
func ApprovePlan(text []byte) []byte {
	at := planBlock.FindIndex(text)
	if at == nil {
		return text
	}
	block := planStatus.ReplaceAll(text[at[0]:at[1]], []byte(`${1}"`+PlanApproved+`"`))
	return slices.Concat(text[:at[0]], block, text[at[1]:])
}

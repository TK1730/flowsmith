package spec_test

import (
	"strings"
	"testing"

	"github.com/TK1730/flowsmith/internal/spec"
)

func planText(json string) []byte {
	return []byte("# 計画\n\n```json\n" + json + "\n```\n\nあとの文\n")
}

func TestParsePlan(t *testing.T) {
	const valid = `{"title":"t","status":"draft","behaviors":[{"id":"B1","behavior":"b","checks":[{"kind":"unit","run":"r"}]}],"checks":[{"run":"r","why":"w"}],"testChanges":[{"file":"./a_test.go","why":"w"}],"settingChanges":[{"file":".claude/a.md","why":"w"}]}`
	plan, err := spec.ParsePlan(planText(valid))
	if err != nil {
		t.Fatal(err)
	}
	if !plan.AllowsSettingChange(".claude/a.md") || plan.AllowsSettingChange("a_test.go") {
		t.Error("AllowsSettingChange が settingChanges のとおりではない")
	}
	if !plan.AllowsTestChange("a_test.go") || plan.AllowsTestChange("b_test.go") {
		t.Error("AllowsTestChange が testChanges のとおりではない")
	}
	if _, err := spec.ParsePlan([]byte(strings.ReplaceAll(string(planText(valid)), "\n", "\r\n"))); err != nil {
		t.Errorf("CRLF: %v", err)
	}

	approved, err := spec.ParsePlan(spec.ApprovePlan(planText(valid)))
	if err != nil || approved.Status != spec.PlanApproved {
		t.Errorf("ApprovePlan: status = %q, %v", approved.Status, err)
	}

	behavior := func(checks string) string {
		return `{"title":"t","status":"draft","behaviors":[{"id":"B1","behavior":"b","checks":[` + checks + `]}]}`
	}
	for name, tt := range map[string]struct{ json, want string }{
		"知らないキー":           {`{"title":"t","check":"x"}`, "check"},
		"空":                {`{}`, "behaviors が空"},
		"余分なもの":            {valid + `{}`, "余分"},
		"status":           {strings.Replace(valid, "draft", "done", 1), "status"},
		"checks がない":       {behavior(""), "checks が空"},
		"kind がない":         {behavior(`{"run":"r"}`), "kind"},
		"知らない kind":        {behavior(`{"kind":"smoke","run":"r"}`), "smoke"},
		"model の why":      {behavior(`{"kind":"model","run":"r","mustFail":"m"}`), "why"},
		"model の mustFail": {behavior(`{"kind":"model","run":"r","why":"w"}`), "mustFail"},
		"unit の mustFail":  {behavior(`{"kind":"unit","run":"r","mustFail":"m"}`), "mustFail"},
		"proof だけ":         {behavior(`{"kind":"proof","run":"r","why":"w","mustFail":"m"}`), "property"},
		"予約した id":          {strings.Replace(valid, "B1", "ALL", 1), "ALL"},
		"パスになる id":         {strings.Replace(valid, "B1", "../x", 1), "../x"},
		"大文字と小文字だけ違う id の重なり": {strings.Replace(valid, `"behaviors":[`, `"behaviors":[{"id":"b1","behavior":"b","checks":[{"kind":"unit","run":"r"}]},`, 1), "重なって"},
	} {
		if _, err := spec.ParsePlan(planText(tt.json)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error = %v, want %q", name, err, tt.want)
		}
	}
	if _, err := spec.ParsePlan([]byte("# 計画\n")); err == nil {
		t.Error("JSON がない: error = nil")
	}
}

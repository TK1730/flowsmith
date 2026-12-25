// Command mergegate は、審査役のエージェントが認めた PR を、機械でも確かめてからマージする。
//
// エージェントの判断が誤っていたり、リリースノートなどの外の文章に誘導されたりしても、
// 決めた範囲の外の PR はマージしない。範囲は .github/merge-scope.yaml で決める。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

const usage = `使い方:
  mergegate check <PR の番号>             マージまで任せる PR か、審査だけの PR かを表示する
  mergegate merge <PR の番号> <コミット>  もう一度確かめ、審査したコミットのままならマージする`

const repo = "TK1730/flowsmith"

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "mergegate:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout io.Writer) error {
	merge := len(args) == 3 && args[0] == "merge"
	if !merge && (len(args) != 2 || args[0] != "check") {
		return errors.New(usage)
	}
	number, err := strconv.Atoi(args[1])
	if err != nil || number <= 0 {
		return fmt.Errorf("PR の番号ではありません: %s", args[1])
	}

	c, err := fetch(ctx, number)
	if err != nil {
		return err
	}
	sc, err := fetchScope(ctx)
	if err != nil {
		return err
	}
	blockers, outside := c.blockers(), c.outside(sc)
	if !merge {
		return report(stdout, c.PR.Head.SHA, blockers, outside)
	}
	if args[2] != c.PR.Head.SHA {
		blockers = append(blockers, fmt.Sprintf("審査したコミット %s のあとに変わっています（今は %s）", args[2], c.PR.Head.SHA))
	}
	if problems := slices.Concat(blockers, outside); len(problems) > 0 {
		return fmt.Errorf("PR %d はマージしません:\n- %s", number, strings.Join(problems, "\n- "))
	}

	// sha を渡すと、確かめたあとにコミットが足されていた場合に GitHub が断る。
	var result struct{ Merged bool }
	err = api(ctx, &result, "-X", "PUT", fmt.Sprintf("repos/%s/pulls/%d/merge", repo, number), "-f", "sha="+c.PR.Head.SHA)
	if err != nil {
		return err
	}
	if !result.Merged {
		return fmt.Errorf("PR %d をマージできませんでした", number)
	}
	_, err = fmt.Fprintf(stdout, "PR %d をマージしました\n", number)
	return err
}

func report(w io.Writer, sha string, blockers, outside []string) error {
	scope := "マージまで任せる"
	if len(outside) > 0 {
		scope = "審査だけ（マージは人が決める）"
	}
	lines := []string{"コミット: " + sha, "範囲: " + scope}
	for _, p := range outside {
		lines = append(lines, "  - "+p)
	}
	if len(blockers) > 0 {
		lines = append(lines, "今はマージできない理由:")
	}
	for _, p := range blockers {
		lines = append(lines, "  - "+p)
	}
	_, err := fmt.Fprintln(w, strings.Join(lines, "\n"))
	return err
}

func fetch(ctx context.Context, number int) (candidate, error) {
	var c candidate
	pull := fmt.Sprintf("repos/%s/pulls/%d", repo, number)
	if err := api(ctx, &c.PR, pull); err != nil {
		return c, err
	}
	if err := api(ctx, &c.Files, pull+"/files?per_page=100"); err != nil {
		return c, err
	}
	commit := fmt.Sprintf("repos/%s/commits/%s", repo, c.PR.Head.SHA)
	var runs struct {
		CheckRuns []checkRun `json:"check_runs"`
	}
	if err := api(ctx, &runs, commit+"/check-runs?per_page=100"); err != nil {
		return c, err
	}
	c.CheckRuns = runs.CheckRuns
	var status struct{ Statuses []status }
	if err := api(ctx, &status, commit+"/status?per_page=100"); err != nil {
		return c, err
	}
	c.Statuses = status.Statuses
	return c, nil
}

// fetchScope は、いつも main の設定を読む。手元や PR のブランチにある設定は使わない。
func fetchScope(ctx context.Context) (scope, error) {
	var content struct{ Content []byte }
	if err := api(ctx, &content, fmt.Sprintf("repos/%s/contents/%s?ref=main", repo, scopeFile)); err != nil {
		return scope{}, err
	}
	return parseScope(content.Content)
}

func api(ctx context.Context, out any, args ...string) error {
	cmd := exec.CommandContext(ctx, "gh", append([]string{"api"}, args...)...) //nolint:gosec // 動かすのは gh だけで、シェルを通さない。引数は番号とコミットから組み立てる
	cmd.Stderr = os.Stderr
	body, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("gh api %s: %w", strings.Join(args, " "), err)
	}
	return json.Unmarshal(body, out)
}

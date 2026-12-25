// Command mergegate は、審査役のエージェントが認めた PR を、機械でも確かめてからマージする。
//
// エージェントの判断が誤っていたり、リリースノートなどの外の文章に誘導されたりしても、
// 決めた範囲の外の PR はマージしない。範囲は docs/pull-requests.md の「自動マージ」にある。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const usage = `使い方:
  mergegate check <PR の番号>             任せてよい範囲の PR かを確かめ、コミットを表示する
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
	problems := c.problems()
	if merge && args[2] != c.PR.Head.SHA {
		problems = append(problems, fmt.Sprintf("審査したコミット %s のあとに変わっています（今は %s）", args[2], c.PR.Head.SHA))
	}
	if len(problems) > 0 {
		return fmt.Errorf("PR %d は人が見ます:\n- %s", number, strings.Join(problems, "\n- "))
	}
	if !merge {
		_, err = fmt.Fprintln(stdout, c.PR.Head.SHA)
		return err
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

func api(ctx context.Context, out any, args ...string) error {
	cmd := exec.CommandContext(ctx, "gh", append([]string{"api"}, args...)...) //nolint:gosec // 動かすのは gh だけで、シェルを通さない。引数は番号とコミットから組み立てる
	cmd.Stderr = os.Stderr
	body, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("gh api %s: %w", strings.Join(args, " "), err)
	}
	return json.Unmarshal(body, out)
}

// Command flowsmith は、手順書と役の定義をもとに coding agent を回す CLI。
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/TK1730/flowsmith/internal/agent"
	"github.com/TK1730/flowsmith/internal/check"
	runner "github.com/TK1730/flowsmith/internal/run"
	"github.com/TK1730/flowsmith/internal/spec"
)

const usage = `使い方:
  flowsmith [--config <パス>] check [<手順書の名前>]
  flowsmith [--config <パス>] run <手順書の名前> --plan <計画の id> ["依頼の文"]

コマンド:
  check  手順書と役の定義に不備がないかを確かめる。名前を省くと全部を確かめる
  run    手順書のとおりにエージェントを動かす。止まったあとに、依頼の文を省いて
         同じ計画の id で動かすと、続きから進む

オプション:
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "flowsmith:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("flowsmith", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprint(stderr, usage)
		flags.PrintDefaults()
	}
	configFile := flags.String("config", "", "設定ファイルの`パス`（既定は .flowsmith/config.yaml）")
	showVersion := flags.Bool("version", false, "バージョンを表示する")
	if err := flags.Parse(args); err != nil {
		return err
	}

	if *showVersion {
		_, err := fmt.Fprintln(stdout, "flowsmith", version())
		return err
	}
	switch command := flags.Arg(0); command {
	case "":
		flags.Usage()
		return nil
	case "check":
		return runCheck(flags.Args()[1:], *configFile, stdout, stderr)
	case "run":
		return runFlow(ctx, flags.Args()[1:], *configFile, stdin, stdout, stderr)
	default:
		return fmt.Errorf("知らないコマンドです: %s", command)
	}
}

func runCheck(args []string, configFile string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("flowsmith check", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 1 {
		return fmt.Errorf("check に渡せる手順書の名前は 1 つです: %q", flags.Args())
	}

	root, err := spec.FindRoot(".")
	if err != nil {
		return err
	}
	result, err := checkFlow(root, configFile, flags.Arg(0), stdout)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "不備はありません（手順書 %d、役の定義 %d）\n", result.Flows, result.Workers)
	return err
}

// checkFlow は検査し、不備があれば全部出して error を返す。
func checkFlow(root, configFile, flow string, stdout io.Writer) (check.Result, error) {
	result, err := check.Run(check.Options{Root: root, ConfigFile: configFile, Flow: flow})
	if err != nil {
		return result, err
	}
	for _, problem := range result.Problems {
		if _, err := fmt.Fprintln(stdout, problem); err != nil {
			return result, err
		}
	}
	if n := len(result.Problems); n > 0 {
		return result, fmt.Errorf("不備が %d 件あります", n)
	}
	return result, nil
}

func runFlow(ctx context.Context, args []string, configFile string, stdin io.Reader, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("flowsmith run", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	plan := flags.String("plan", "", "計画の id")
	// flag は最初の引数で読むのをやめるので、引数のあとに書いた --plan も読めるように続ける。
	var names []string
	for {
		if err := flags.Parse(args); err != nil {
			return err
		}
		if flags.NArg() == 0 {
			break
		}
		names = append(names, flags.Arg(0))
		args = flags.Args()[1:]
	}
	switch {
	case len(names) == 0:
		return errors.New("動かす手順書の名前を書いてください")
	case *plan == "":
		return errors.New("--plan に計画の id を書いてください（例: --plan login-reset）")
	case len(names) > 2:
		return fmt.Errorf("引数が多すぎます。依頼の文は引用符で囲んでください: %q", names)
	}
	request := ""
	if len(names) == 2 {
		request = strings.TrimSpace(names[1])
	}

	root, err := spec.FindRoot(".")
	if err != nil {
		return err
	}
	if _, err := checkFlow(root, configFile, names[0], stdout); err != nil {
		return err
	}
	return runner.Run(ctx, runner.Options{
		Root: root, ConfigFile: configFile, Flow: names[0], Plan: *plan, Request: request,
		Agent: agent.Claude{}, Approver: &terminal{in: bufio.NewReader(stdin), out: stdout}, Out: stdout,
	})
}

func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" {
		return "(devel)"
	}
	return info.Main.Version
}

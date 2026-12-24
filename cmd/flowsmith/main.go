// Command flowsmith は、手順書と役の定義をもとに coding agent を回す CLI。
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"github.com/TK1730/flowsmith/internal/check"
	"github.com/TK1730/flowsmith/internal/spec"
)

const usage = `使い方:
  flowsmith [--config <パス>] check [<手順書の名前>]

コマンド:
  check  手順書と役の定義に不備がないかを確かめる。名前を省くと全部を確かめる

オプション:
`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "flowsmith:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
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
	result, err := check.Run(check.Options{Root: root, ConfigFile: configFile, Flow: flags.Arg(0)})
	if err != nil {
		return err
	}
	for _, problem := range result.Problems {
		if _, err := fmt.Fprintln(stdout, problem); err != nil {
			return err
		}
	}
	if n := len(result.Problems); n > 0 {
		return fmt.Errorf("不備が %d 件あります", n)
	}
	_, err = fmt.Fprintf(stdout, "不備はありません（手順書 %d、役の定義 %d）\n", result.Flows, result.Workers)
	return err
}

func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" {
		return "(devel)"
	}
	return info.Main.Version
}

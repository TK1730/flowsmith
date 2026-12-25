# flowsmith を囲いの中で動かす

`flowsmith run` は、AI が書いたコードとテストを、使う人の権限で動かす。無人で回すときや、よく知らないリポジトリで使うときは、flowsmith ごと囲いの中で動かす。Claude Code だけを囲っても、flowsmith が動かす完了条件のコマンドは囲えない。

この文書の手順は、Claude Code の公式の文書をもとに書いた。flowsmith を実際にこの形で動かして確かめてはいない。

## flowsmith だけで守れること、守れないこと

| 内容 | 守れるか |
| --- | --- |
| レビュー役が、ファイルを書き換えたりコマンドを動かしたりする | 守れる（道具を渡さない。読むだけのコマンドは動く） |
| 実装役が、危ない操作をする | 一部（Claude Code の分類器が断る。見落としはありうる） |
| 実装役が、エージェントの設定、スキル、Git のフックと設定を変える | 変わったあとに気づいて、人に聞く |
| 作業ツリーの外のファイル（ホームの設定、もとの作業ツリーなど）を変える | 守れない |
| AI が書いたテストが、ファイルを消したり、外と通信したりする | 守れない |

下の 2 つは、囲いがないと防げない。

## 選び方

| 方法 | 向いている人 | 守りの強さ |
| --- | --- | --- |
| 開発コンテナ | 無人で回す人 | 渡したフォルダーと、コンテナの中のものにしか触れない。通信も絞れる |
| WSL2（Windows） | まず手軽に分けたい人 | Linux の側で動く。ただし `/mnt/c` から Windows のファイルに触れるので、囲いとしては弱い |

どちらでも、次を守る。

- 渡すのは、そのリポジトリだけにする。`~/.ssh` やクラウドの認証ファイルは渡さない。
- GitHub のトークンを渡すなら、そのリポジトリだけに使える、期限の短いものにする。
- 囲いの中でも、サインインした Claude Code の認証は AI から読める場所にある。

## 開発コンテナ

動かす先のリポジトリに `.devcontainer/devcontainer.json` を置く（[Claude Code の文書](https://code.claude.com/docs/en/devcontainer)）。`image` は、そのリポジトリのテストが動くものに替える。

```json
{
  "image": "mcr.microsoft.com/devcontainers/base:ubuntu",
  "features": {
    "ghcr.io/anthropics/devcontainer-features/claude-code:1.0": {}
  }
}
```

1. VS Code の「Dev Containers: Rebuild Container」で開く。
2. コンテナの中で `claude` を動かしてサインインする。
3. Linux 用の `flowsmith` をコンテナの中に置いて、`flowsmith run` を動かす。

作り直してもサインインを残す方法と、通信先を絞る方法は、同じ文書にある。

## WSL2

1. WSL2 の中に、Git と Claude Code、そのリポジトリの道具を入れる。
2. リポジトリは、`/mnt/c` の下ではなく、WSL2 の中（`~/` の下など）に clone する。
3. WSL2 の中で Claude Code にサインインし、Linux 用の `flowsmith` を動かす。

Claude Code の [Bash のサンドボックス](https://code.claude.com/docs/en/sandbox-setup.md) も WSL2 で使える。ただし、公式に「安全の境界ではない」とされていて、flowsmith が動かす完了条件は対象にならない。

# 開発に使うスキル

flowsmith を開発するときに使う、ほかの人のスキル集。ファイルとして `.claude/skills/` に置き、版を固定している。flowsmith が動かす先のリポジトリで使うスキルの話ではない（そちらは `docs/format.md`）。

## 入れたもの

| スキル集 | 数 | 固定した版 | ライセンス |
| --- | --- | --- | --- |
| [Matt Pocock skills](https://github.com/mattpocock/skills) | 24 | `688f28b1fffc493a91d0d92f4a41ec1a8a853194` | MIT（`.claude/licenses/mattpocock-skills.txt`） |
| [pstack](https://github.com/cursor/plugins/tree/main/harness/pstack/claude-code)（本家の Claude Code 向け） | 56 | `3f7f415a493a0d5d42c8a178469f0146e8e7f6a1` | MIT（`.claude/licenses/pstack.txt`） |

どのスキルがどちらのものかは `skills-lock.json` にある。迷ったら `/ask-matt`（Matt）か `/poteto-help`（pstack）に聞く。

pstack のスキルは、スキルの外にあるファイルも読む。そのため `.claude/docs/`（Claude Code での読み替え表と使い方）と `.claude/agents/`（サブエージェント 2 つ）も同じ版から写した。この 2 つは `skills-lock.json` の対象外。

## 入れなかったもの

| スキル | 理由 |
| --- | --- |
| Matt の `code-review` | Claude Code に元からある `/code-review` と名前が同じ。`implement` などから呼ばれたときは、元からあるほうを使う |
| Matt の `triage` | 外から来る課題を仕分けるためのもので、1 人の開発ではまだ要らない |
| Matt の `teach` | pstack の `teach` と名前が同じ。変更の説明に使える pstack のほうを残した |
| pstack の `tdd` | Matt の `tdd` と名前が同じ。Matt の `implement` が前提にしているほうを残した |
| pstack の `statechart` | 4.9 MB と大きく、TLA+ か Lean がないと動かない。形式検証を始めるときに入れる |
| pstack の `make-bot-ui`、`typescript-best-practices` | このリポジトリでは使わない |

## 似ているスキルの使い分け

| やりたいこと | 使うもの |
| --- | --- |
| 作る前に、質問で考えを詰める | `/grill-with-docs`、`/grill-me` |
| 言葉がわからないものを整理する | `/reframe` |
| 変更で何が壊れうるかを調べる | `/blast-radius` |
| マージの危なさを書く | `pr` の Merge Danger（戻せる変更か、影響の広さ） |
| 1 つの作業を手順に沿って進める | `/poteto-mode`。課題に分けた仕様があるなら `/implement-spec` |
| 作業を振り返る | 環境を直すなら `/retro`、スキルを直すなら `/reflect` |

## 版を上げる

上げる前に、新しい版の差分（とくにスクリプトと、外へ書き込む指示）を読む。

```sh
export DISABLE_TELEMETRY=1
npx skills@1.12.2 add https://github.com/mattpocock/skills/tree/<commit>/skills/engineering -a claude-code --copy -y -s <名前...>
npx skills@1.12.2 add https://github.com/mattpocock/skills/tree/<commit>/skills/productivity -a claude-code --copy -y -s <名前...>
npx skills@1.12.2 add https://github.com/cursor/plugins/tree/<commit>/harness/pstack/claude-code/skills -a claude-code --copy -y -s <名前...>
```

- `<commit>` は省略しない 40 文字で書く。pstack を上げたら、`.claude/docs/` と `.claude/agents/` も同じ版から写し、上の表の版を直す。
- `skills install` は使わない。`.agents/skills/` にも同じものを作ってしまう。
- `.claude/skills/` の中は手で直さない。このリポジトリでの決まりは `CLAUDE.md` に書く。

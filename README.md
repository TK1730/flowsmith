# flowsmith（仮称）

手順書（Markdown）と役の定義（YAML）をもとに、coding agent を CLI で回すツール。検討中。

- 調査: [docs/research.md](docs/research.md)
- 決めたこと: [docs/decisions.md](docs/decisions.md)
- 手順書と役の定義の書き方（下書き）: [docs/format.md](docs/format.md)
- PR のマージ判断材料の書き方: [docs/pull-requests.md](docs/pull-requests.md)

## 使い方

今あるのは、手順書と役の定義に不備がないかを確かめる `check` だけ。

```sh
go run ./cmd/flowsmith check          # すべての手順書と役の定義
go run ./cmd/flowsmith check feature  # .flowsmith/flows/feature.md と、そこから呼ぶ役の定義
```

確かめる中身は [docs/format.md](docs/format.md) の「check が確かめること」にある。

## 開発

必要なのは Git と [mise](https://mise.jdx.dev/) だけ。Go やリンターは mise が、`mise.toml` に書いたバージョンで入れる。

```sh
# mise を入れる（Windows は `winget install jdx.mise`、macOS は `brew install mise`、Linux と WSL は `curl https://mise.run | sh`）
mise trust      # このリポジトリの mise.toml を信頼する
mise install    # Go、リンターなどを入れる
mise run setup  # Git フックを入れる
```

| コマンド | すること |
| --- | --- |
| `mise run fmt` | 整形する |
| `mise run lint` | リンターをかける |
| `mise run test` | テストを実行する |
| `mise run check` | PR を出す前の検査をまとめて実行する（CI と同じ） |

コミットのときに整形とリンター、プッシュのときにテストが自動で走る。

道具や依存の新しい版は、[Renovate](https://docs.renovatebot.com/) が週に 1 回 PR で知らせる（設定は `renovate.json5`）。小さな更新は、検査に通れば自動でマージされる（線引きは [docs/pull-requests.md](docs/pull-requests.md) の「自動マージ」）。脆弱性は、GitHub の Security タブにある Dependabot のアラートでも確かめられる。手で上げるときは、`mise.toml` の番号を直し、`mise lock` を実行して `mise.lock` も一緒にコミットする。

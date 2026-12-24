# flowsmith（仮称）

手順書（Markdown）と役の定義（YAML）をもとに、coding agent を CLI で回すツール。検討中。

- 調査: [docs/research.md](docs/research.md)
- 決めたこと: [docs/decisions.md](docs/decisions.md)
- 手順書と役の定義の書き方（下書き）: [docs/format.md](docs/format.md)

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

道具のバージョンを上げるときは、`mise outdated` で新しい版を見て、`mise.toml` の番号を直し、`mise lock` を実行して `mise.lock` も一緒にコミットする。

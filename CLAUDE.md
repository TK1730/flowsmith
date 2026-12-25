# flowsmith（仮称）

手順書（Markdown）と役の定義（`worker.md`。先頭の YAML に設定、本文に指示文）をもとに、coding agent を CLI で回すツール。
流れの例: 計画 → 実装 → 検証 → レビュー → PR 作成 → 振り返り。

## 今の段階

設計を検討しながら作り始めた段階。動くのは、手順書と役の定義を検査する `flowsmith check` と、手順書のとおりにエージェントを動かす `flowsmith run`。会話で方針を決めていく。

- 決めたことと理由: `docs/decisions.md`
- 手順書と役の定義の書き方（下書き）: `docs/format.md`（まだ決めていないことは、最後の「決めたいこと」と「後で決めること」にある）
- 類似ツールの調査: `docs/research.md`
- 元になる自作ハーネス: `~/workspace/PBT_web_dev/PBT_web/.harness/`
  - `config.json` の `pipeline`（loop: build → verify → review、after: pr → retro）と `checks` / `protected` / `frozen` / `lanes`
  - `factory.py`（順番と差し戻し）、`stages/*.py`（各段階）、`agents/*.toml`（agent 定義）、`prompts/*.md`
  - 参照するだけで、PBT_web 側は書き換えない

## 進め方

- 決めたことは `docs/decisions.md` に、日付と理由を付けて残す
- PR には、マージしてよいかを人が決めるための材料を付ける。書き方は `docs/pull-requests.md`
- ユーザーとは日本語で話す。音声入力なので聞き取りの揺れがある（例:「ドットハーメス」= `.harness`、「トムルカヤモル」= TOML か YAML）

## 開発

- Go やリンターは mise で入れる。バージョンは `mise.toml` だけに書く（手順は `README.md` の「開発」）
- コードを変えたら `mise run fmt` で整形し、`mise run check` が通ることを確かめる。CI も同じものを実行する
- リンターの指摘は直す。`//nolint` を使うときは、対象のリンター名と理由を書く

## スキル

`.claude/skills/` に Matt Pocock skills と pstack が入っている（一覧と更新の仕方: `docs/skills.md`）。スキルの指示と次の決まりがぶつかったら、こちらを優先する。

- PR のマージと自動マージの設定は、ユーザーの了承なしにしない（pstack の `shipping`、`autopilot-full` など）。了承ずみなのは、`docs/pull-requests.md` の「審査と自動マージ」の手順どおりのマージだけ
- 決めたことは `docs/decisions.md` に書く。`docs/adr/` は作らない
- PR の説明の形は、このリポジトリの決まりに従う。`pr` と pstack の `opening-a-pr` は、中身の考え方だけを使う
- pstack の文書にある `/pstack:<名前>` と `pstack:<エージェント>` は、`pstack:` を外して読む。サブエージェントを立てるときは `model` を必ず渡す

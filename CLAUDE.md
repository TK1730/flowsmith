# flowsmith（仮称）

手順書（Markdown）から、coding agent 用のワークフロー定義（TOML / YAML）を作り、CLI で回すツール。
流れの例: 計画 → 実装 → 検証 → レビュー → PR 作成 → 振り返り。

## 今の段階

設計前の検討段階。コードはまだない。会話で方針を決めていく。

- 類似ツールの調査: `docs/research.md`（最後に「次に決めたいこと」がある）
- 元になる自作ハーネス: `~/workspace/PBT_web_dev/PBT_web/.harness/`
  - `config.json` の `pipeline`（loop: build → verify → review、after: pr → retro）と `checks` / `protected` / `frozen` / `lanes`
  - `factory.py`（順番と差し戻し）、`stages/*.py`（各段階）、`agents/*.toml`（agent 定義）、`prompts/*.md`
  - 参照するだけで、PBT_web 側は書き換えない

## 進め方

- 決めたことは `docs/decisions.md` に、日付と理由を付けて残す
- ユーザーとは日本語で話す。音声入力なので聞き取りの揺れがある（例:「ドットハーメス」= `.harness`、「トムルカヤモル」= TOML か YAML）

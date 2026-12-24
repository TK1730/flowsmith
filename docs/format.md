# 手順書と役の定義の書き方（下書き）

`docs/decisions.md` に記録した決定をもとにした下書き。まだ決まっていない点は、最後の「決めたいこと」にまとめた。

## 全体の考え方

- 人が書くのは、流れ（手順書）と、エージェントごとの定義（役の定義）。イメージは、チームリーダーが部下のエージェントの定義をもとに呼び出す形。
- 完了条件は、AI の指示役が計画の中に JSON で書く。人はそれを承認する。承認したら固定する。
- 人が確かめるのは、期待する振る舞いを満たすかだけ。コードの細かい所は見ない。
- 合否は flowsmith が機械で決める。実装した AI も、終える前に自分で確かめる。
- 1 回のセッションは短くする。実装は期待する振る舞いごとに区切り、1 つを 1 回のセッションでやりきらせる。
- キーの名前は、名前から動きが想像できるものにする。

## ファイルの並び

既定では、使う側のリポジトリに次のように置く。計画・進み具合・実行の記録の置き場所は、設定ファイルで変えられる。

```
.flowsmith/
  config.yaml                  設定ファイル（人が書く。省いてもよい）
  flows/
    feature.md                 手順書（人が書く。流れ 1 つにつき 1 枚）
  workers/
    planner/worker.md          役の定義（人が書く。エージェント 1 つにつき 1 枚）
    implementer/worker.md
    code-reviewer/worker.md
    ui-reviewer/worker.md
  plans/
    login-reset.md             計画（AI の指示役が書き、人が承認する。完了条件の JSON を含む）
  progress/
    login-reset.json           進み具合（flowsmith が書き、作業のブランチにコミットする）
  runs/                        実行の記録（flowsmith が書く。git には入れない）
.agents/skills/                スキル（すでにある置き場所をそのまま使う。版は skills-lock.json）
```

- 手順書、計画、進み具合、設定ファイルは、flowsmith 独自の形にする。
- 役の定義（`workers/`）は、Open Factory Spec（OFS）の形を借りる。
- スキルは flowsmith では持たない。

## 設定ファイル

`.flowsmith/config.yaml` に YAML で書く。ファイルごと省いてもよく、省いた項目は既定の値になる。別の場所の設定ファイルを使うときは、`flowsmith --config <パス>` で指定する。

```yaml
paths:
  plans: docs/plans
  progress: .flowsmith/progress
  runs: .flowsmith/runs
```

| キー | 中身 | 既定の値 |
| --- | --- | --- |
| `paths.flows` | 手順書を置く場所 | `.flowsmith/flows` |
| `paths.workers` | 役の定義を置く場所 | `.flowsmith/workers` |
| `paths.plans` | 計画を書き出す場所 | `.flowsmith/plans` |
| `paths.progress` | 進み具合を書き出す場所 | `.flowsmith/progress` |
| `paths.runs` | 実行の記録を書き出す場所 | `.flowsmith/runs` |

`.harness` の `config.json` にあった、触ってはいけないファイル（`protected`、`frozen`）などは、決まったらこのファイルに足す。

## 手順書

### 全体の形

- 手順書 1 枚が 1 つの流れになる。ファイル名（`feature`）が流れの名前になる。
- `#` の見出しは題名にする。その下の文は全体の説明として、すべての段階の AI に渡す。
- `##` の見出し 1 つが 1 つの段階になる。段階は上から順に進む。見出しの文字（`計画`、`実装` など）が段階の名前になる。
- `###` の見出しは、1 つの段階の中で同時に動かすエージェントに使う（レビューを観点ごとに分けるとき）。エージェントが 2 つなら、`###` が 2 つ、役の定義のファイルも 2 つになる。
- 段階の中にある「キー: 値」の行と、その下に続く `- ` の行は、flowsmith が読む。キーは英語で書く。それ以外の文は、その段階の AI への指示になる。

### 例

```markdown
# 機能を足す

ふつうの機能追加の流れ。

## 計画
worker: planner
inputs:
- request
- plan
approval: 期待する振る舞いと完了条件を承認しますか

依頼を読んで計画を書く。期待する振る舞いは、1 回のセッションでやりきれる大きさに分ける。

## 実装
worker: implementer
forEach: behavior
rules:
- `docs/constraints.md`
requiredSkills:
- tdd
optionalSkills:
- ui-craft: 新しい画面を作るとき
verify: plan

受け持った振る舞いを実装する。終える前に、その振る舞いを自分で確かめる。

## レビュー
onFail: 実装
maxAttempts: 3

### コード
worker: code-reviewer
rules:
- `REVIEW.md`
requiredSkills:
- code-review
inputs:
- plan
- diff

### 見た目
worker: ui-reviewer
whenChanged:
- `frontend/**/*.tsx`
setup:
- `npx playwright test e2e/shots`
inputs:
- plan
- diff
- `.flowsmith/shots/*.png`

## PR
worker: pr-writer
requiredSkills:
- pr
inputs:
- plan

期待する振る舞いごとに、確かめた結果を PR に書く。
```

### キー

| キー | 書く場所 | 中身 | 省いたとき |
| --- | --- | --- | --- |
| `worker` | エージェントを動かす段階 | 動かすエージェントの名前（役の定義のディレクトリ名） | 省けない。ただし `###` を持つ `##` には書かない |
| `whenChanged` | 同上 | ファイルのパターン。差分がどれにも当たらなければ、このエージェントを動かさない（合格として扱う） | いつも動かす |
| `setup` | 同上 | エージェントを起動する前に flowsmith が実行するコマンド。失敗したら不合格にする | なし |
| `inputs` | 同上 | エージェントに渡すもの。下の「渡すもの」の表にある名前か、ファイルのパス | `plan` と `diff` |
| `rules` | 同上 | 毎回、指示文にそのまま入れるファイル | なし |
| `requiredSkills` | 同上 | 読んだかどうかを flowsmith が確かめるスキル | なし |
| `optionalSkills` | 同上 | 「名前: 読むとき」の形で書く。読むかどうかは AI が決める | なし |
| `forEach` | 同上 | `behavior` と書くと、計画の期待する振る舞い 1 つにつき 1 回ずつ、新しいセッションで動かす | 段階全体を 1 回で動かす |
| `verify` | 同上 | `plan` と書くと、段階が終わったあとに、計画の完了条件を flowsmith が確かめる | なし |
| `approval` | `##` | 人への質問。段階が終わったあとに flowsmith が止まって人に聞き、承認されたら合格 | なし |
| `onFail` | `##` | 不合格のときに戻す先の段階の名前 | その段階をもう一度 |
| `maxAttempts` | `##` | やり直しの上限の回数 | 3 |
| `next` | `##` | 次の段階の名前 | 1 つ下の `##` |

- 「エージェントを動かす段階」は、`###` がなければ `##`、`###` があれば各 `###` を指す。
- パスとコマンドは `` ` `` で囲む。
- `worker` と `inputs` は OFS の流れの定義（blueprint）と同じ名前にした。ただし `inputs` は、OFS では文章で書くが、flowsmith では渡すものの一覧を書く。
- OFS の `to`（次の段階）と `gates`（人への質問）は、名前から動きが想像しにくいので、`next` と `approval` にした。

### 渡すもの

| 名前 | 中身 |
| --- | --- |
| `request` | `flowsmith run` に渡した依頼の文 |
| `plan` | 計画のファイル。まだなければ、計画を書く場所として渡す |
| `diff` | 実行を始めたコミットから、今までの差分 |
| `` `パス` `` | ファイルかパターン（例: 準備で撮った画面の写真） |

次の 3 つは、書かなくても渡す。

- 進み具合（下の「進み具合」）。すべての段階の AI に渡す。
- 受け持つ振る舞い。`forEach: behavior` のとき、その回で受け持つ 1 つを渡す。
- 差し戻されたときの理由と証拠（指摘）。戻り先の AI に渡す。

### 合否の決め方

flowsmith は、段階が終わるたびに次を確かめる。1 つでも満たさなければ不合格にする。

- `forEach: behavior` なら、受け持った振る舞いの `check` が通り、それまでに合格した振る舞いの `check` も通ったままであること（1 回ごとに確かめる）。
- `verify: plan` があれば、計画の完了条件（下の「計画と完了条件」）のコマンドがすべて通ること。
- レビュー役（`workerRole: REVIEW`）なら、重さが `important` の指摘が 0 件であること。
- `approval` があれば、人が承認したこと。差し戻すときに人が書いた言葉は、指摘として渡す。
- 必須スキルを読んでいること。

次のときは、差し戻さずにその場で止める。

- レビュー役が作業ツリーを書き換えた。
- 承認したあとの計画の中身が変わった。

### 不合格のとき

- 理由と証拠（コマンドの出力や指摘）を付けて、`onFail` に書いた段階へ戻す。戻った段階から、もう一度順に下へ進む。
- `forEach: behavior` の段階へ戻ったときは、まだ合格していない振る舞いと、指摘に関わる振る舞いだけをやり直す。
- `maxAttempts` の回数を超えたら止めて、人に渡す。作業ツリーはそのまま残す。

### セッションの大きさ

- 各段階は、新しいセッションの AI が受け持つ。AI に見せるのはその段階の部分だけで、後の段階は見せない。先が見えると、今の段階を早く切り上げたくなるため。
- 1 回のセッションは短くする。40 万トークンを使うような長いセッションにはしない。
- 実装は `forEach: behavior` で、期待する振る舞いごとに区切る。区切った 1 つを、1 回のセッションでやりきらせる。途中までの作業を、引き継ぎのメモで次に渡す作りにはしない。
- そのため、計画を書く AI には、期待する振る舞いを 1 回のセッションでやりきれる大きさに分けさせる。
- 振る舞いの中での段取り（どう実装するか、どのスキルを使うか）は AI に任せる（決めたこと「実装の段取りは AI に任せる」）。

### AI に渡す指示文の組み立て

flowsmith は、次の順に並べて 1 つの指示文にする。

1. 役の定義の本文（`worker.md`）
2. 手順書全体の説明（`#` の下の文）
3. その段階の文
4. ルール（ファイルの中身をそのまま入れる）
5. 必須スキル（始める前に読むもの）
6. 任意スキル（名前と、読むとき）
7. 進み具合
8. 渡すもの
9. 受け持つ振る舞い（`forEach: behavior` のとき）
10. 完了条件（期待する振る舞いと、確かめるコマンド）。終える前に自分で確かめるように書き添える
11. 指摘（差し戻されたときだけ）

## 計画と完了条件

### だれが書き、だれが承認するか

1. 計画の段階で、AI の指示役が計画を書く。完了条件は、計画の中に JSON で書く。
2. `approval` で、人が承認する。人が見るのはおもに「期待する振る舞い」で、コードの細かい所は見ない。
3. 承認されたら、flowsmith は計画のハッシュを記録して固定する。以後、計画の中身が変わったらその場で止める。
4. 実装した AI は、終える前に完了条件を自分で確かめる。そのあとで、flowsmith がもう一度確かめる。

### 計画のファイル

設定ファイルの `paths.plans`（既定は `.flowsmith/plans`）に、`<id>.md` で置く。人が読むための文と、flowsmith が読む JSON のブロック 1 つからなる。flowsmith が読むのは JSON のブロックだけ。`.harness` の計画（HTML の中の JSON）と同じ考え方。

````markdown
# ログイン画面にパスワードの再設定を足す

（背景、決めたことなど。人が読むための文）

```json
{
  "title": "ログイン画面にパスワードの再設定を足す",
  "status": "draft",
  "behaviors": [
    {
      "id": "B1",
      "behavior": "ログイン画面の「パスワードを忘れた」から、メールアドレスを入れて再設定のメールを送れる",
      "check": "pnpm --filter frontend test -- reset-password"
    },
    {
      "id": "B2",
      "behavior": "登録されていないメールアドレスでも、登録の有無がわからない同じ表示になる",
      "check": "pnpm --filter frontend test -- reset-password-unknown"
    }
  ],
  "checks": [
    {
      "run": "pnpm --filter frontend test",
      "why": "足したテストと、もとからあるテストがすべて通る"
    },
    {
      "run": "pnpm exec oxlint",
      "why": "リンターが通る"
    }
  ]
}
```
````

| キー | 中身 |
| --- | --- |
| `title` | 計画の題名 |
| `status` | `draft`（書いている途中）か `approved`（承認ずみ）。`approved` にするのは flowsmith で、人が `approval` で承認したとき |
| `behaviors` | 期待する振る舞い。上から順に実装する。`behavior` は人が読んで判断できる文 1 つで書く。`check` は、その振る舞いを確かめるコマンド |
| `checks` | 振る舞いのほかに通すべきコマンド。`run` がコマンド、`why` が通すべき理由。`.harness` の計画の `accept` と同じ形 |

`verify: plan` で flowsmith が実行するのは、`behaviors` の `check` と、`checks` の `run` のすべて。どれも終了コードが 0 なら合格。

## 進み具合

段階ごと、振る舞いごと、やり直しごとに新しいセッションになるので、どこまで進んだかを JSON に書き残して、次の AI に渡す。

### 計画とは別のファイルにする

計画は承認したら固定する。進み具合は段階が終わるたびに変わるので、計画の中には書けない。設定ファイルの `paths.progress`（既定は `.flowsmith/progress`）に、`<計画の id>.json` で置く。`.harness` の進み具合のチェックリスト（`.harness/runs/<id>.json`）と同じ考え方。

### 例

```json
{
  "plan": "login-reset",
  "flow": "feature",
  "base": "3f2a9c1",
  "branch": "flowsmith/login-reset",
  "attempt": 2,
  "stages": {
    "計画": "passed",
    "実装": "passed",
    "レビュー": "failed",
    "PR": "pending"
  },
  "behaviors": {
    "B1": { "passed": true, "checkedAt": "2026-12-17T15:02:00Z", "attempts": 1, "commits": ["a1b2c3d"] },
    "B2": { "passed": false, "checkedAt": "2026-12-17T15:20:00Z", "attempts": 2, "commits": ["e4f5a6b", "c7d8e9f"] }
  },
  "runs": ["20261217-150000-feature"]
}
```

| キー | 中身 |
| --- | --- |
| `plan`、`flow` | 計画の id と、流れの名前 |
| `base`、`branch` | 始めたコミットと、作業のブランチ |
| `attempt` | レビューなどから何回差し戻されたか |
| `stages` | 段階ごとの状態。`pending`（まだ）、`running`（動いている）、`passed`（合格）、`failed`（不合格） |
| `behaviors` | 期待する振る舞いごとに、最後に確かめた結果と日時、取り組んだ回数、その振る舞いのためのコミット |
| `runs` | 実行の記録（`runs/`）の名前 |

### 書き方の決まり

- 書くのは flowsmith だけ。AI にはこのファイルを書き換えさせない。
- 合否にかかわる所（`stages` と `behaviors` の `passed`）は、flowsmith が確かめた結果だけを書く。AI の「できた」は書かない。
- 段階が終わるたび、振る舞い 1 つが終わるたびに書き、作業のブランチにコミットする。途中で止まっても、ブランチを見ればどこまで進んだかがわかる。
- 費用や指摘の中身などの細かい結果は、ここには書かず、実行の記録（`runs/`）に置く。

### コミットと振る舞いを結びつける

- コミットは細かくする。1 つのコミットは、1 つの振る舞いのためのものにする。
- コミットには、どの振る舞いのためかを示す行（`Behavior: B1`）を付ける。AI が途中でコミットするときも付けさせる。
- 振る舞い 1 つが合格したとき、コミットされていない変更が残っていれば、flowsmith がその行を付けてコミットする。
- flowsmith は、この行を読んで、進み具合の `commits` に書く。

## 役の定義（worker.md）

OFS の `workers/<名前>/worker.md` と同じ形にする。エージェント 1 つにつき 1 ファイル書く。先頭の YAML にモデルなどの設定を書き、本文にそのエージェントへの指示文を書く。エージェントの名前は、ディレクトリ名で決まる。

### 例

```markdown
---
description: 計画のとおりに実装する
workerRole: IMPLEMENT
harness:
  type: claude
  model: claude-opus-5-5
  reasoningLevel: xhigh
budgetUsd: 5
timeoutMinutes: 60
---

あなたは実装役です。受け持った振る舞いを、テストを先に書いてから実装します。
```

```markdown
---
description: 画面の写真と差分を見て、見た目と使い勝手を確かめる
workerRole: REVIEW
harness:
  type: claude
  model: claude-sonnet-5-5
  reasoningLevel: high
budgetUsd: 2
timeoutMinutes: 20
mcpServers:
  playwright:
    command: npx
    args: ["@playwright/mcp@latest"]
---

あなたは見た目のレビュー役です。渡された画面の写真と差分を見て、計画とのずれや使いにくい所を探します。
```

`mcpServers` は、レビュー役に自分でブラウザを動かさせたいときだけ書く。写真を渡すだけなら要らない。

### キー

| キー | 出どころ | 中身 |
| --- | --- | --- |
| `description` | OFS | エージェントの説明 |
| `workerRole` | OFS | `REVIEW` にすると、読み取り専用で動かし、指摘を下の JSON で返させる。ほかの値（`IMPLEMENT` など）は今は特別な扱いをしない。省いたら `CUSTOM` |
| `harness.type` | OFS | 動かす CLI。最初は `claude` だけに対応する |
| `harness.model` | OFS | モデルの名前 |
| `harness.reasoningLevel` | OFS | 考える量。Claude では effort にあたる |
| `mcpServers` | OFS | 使わせる MCP サーバー。`command`（`args`、`env`）か `url`（`headers`）で書く |
| `budgetUsd` | flowsmith | 1 回の起動で使ってよい金額の上限 |
| `timeoutMinutes` | flowsmith | 1 回の起動の時間の上限 |
| `disallowedTools` | flowsmith | 使わせないツール |

OFS と違う点が 2 つある。

- `model` を単独では書かない。OFS では、単独の `model` は Warp 自身のエージェントを指すため。flowsmith では、いつも `harness` の下に `type` と `model` を書く。
- 上の表にないキー（OFS の `runner`、`secrets`、`networkPolicy` など）は、`flowsmith check` で止める。知らないキーを止めるのは OFS と同じ。

### レビュー役が返すもの

`workerRole: REVIEW` のエージェントは、最後に次の形の JSON を返す。flowsmith はこれを受け取り、合否を決める。読み取れなかったときは合格にしない。

```json
{
  "findings": [
    {
      "severity": "important",
      "behavior": "B1",
      "file": "frontend/login.tsx",
      "line": 42,
      "reason": "パスワードが空でも送信できる"
    }
  ]
}
```

- `severity` は 3 つ: `important`（直すまで先へ進めない）、`nit`（小さな直し）、`pre-existing`（もとからある問題）。
- `behavior` は、指摘に関わる振る舞いの id。差し戻したときに、どの振る舞いをやり直すかを flowsmith が決めるのに使う。1 つに絞れないときは `null` にする。
- 合否（pass / fail）はレビュー役に返させない。合否を決めるのは flowsmith だから。

## スキル

- flowsmith は自分ではスキルを持たない。動かす先のリポジトリにある `.agents/skills/<名前>/SKILL.md` と `.claude/skills/<名前>/SKILL.md` から探す。
- ほかのリポジトリのスキルを入れるときは、すでにある仕組み（`npx skills add`）を使う。スキルは `.agents/skills/` に入り、出所とハッシュが `skills-lock.json` に残る。
- プラグインで入れたスキル（pstack など）も、使うならこの仕組みでリポジトリに入れる。入れられるかは確かめる。
- 手順書の `requiredSkills` と `optionalSkills` には、SKILL.md の `name` を書く。見つからない名前があれば、`flowsmith check` で止める。
- 実行の記録に、使ったスキルの SKILL.md のハッシュを残す。

### 必須スキルを読んだかの確かめ方

AI の記録を見て、その SKILL.md を開いたかを調べる。Claude なら、Read か Skill のツール呼び出しがあるかを見る。開いていなければ不合格にする。

## 実行の記録

1 回の実行の記録を、設定ファイルの `paths.runs`（既定は `.flowsmith/runs`）の下の `<日時>-<流れの名前>/` に残す。これが検査証になる。

- `run.json`: 手順書・役の定義・計画（承認したとき）のハッシュ、使ったスキルのハッシュ、始めたコミット、段階ごとの結果と費用
- `<段階>/<回>/`: AI に渡した指示文、AI の記録、完了条件の出力、指摘

振り返り（retro）は、この記録を集めて使う。

## CLI（仮）

```
flowsmith check feature
flowsmith run feature --plan login-reset "ログイン画面にパスワードの再設定を足す"
```

- `check`: 設定ファイル、手順書、役の定義を読み、エージェント・スキル・キーに不備がないかを確かめる。中身は下の「check が確かめること」にある。
- `run`: 手順書のとおりに回す。作業は、新しいブランチ（worktree）の上で行う。途中で止まったものは、進み具合を読んで、まだ合格していない最初の段階（と振る舞い）から続ける。
- `retro` の形は後で決める。

### check が確かめること

`flowsmith check feature` は、その手順書と、そこから呼ぶ役の定義を確かめる。名前を省くと、すべての手順書と役の定義を確かめる。見つけた不備は `ファイル:行: 内容` の形で全部出し、1 件でもあれば終了コードを 1 にする。

リポジトリのルートは、今いる場所から上へたどって、`.git` のある所とする。設定ファイルに書くパスは、そのルートから数える。`--config` のパスは、今いる場所から数える。

| 対象 | 不備にするもの |
| --- | --- |
| 設定ファイル | 知らないキー、空の値 |
| 手順書の形 | 題名か段階がない、同じ名前の段階、知らないキー、同じ場所に 2 回書いたキー、`##` と `###` の書く場所の違い、値の形の違い |
| 手順書が指すもの | 役の定義、ルールのファイル、スキル、`onFail` と `next` の段階がない |
| 手順書の流れ | `next` が輪になっていて終わらない、レビュー役に `forEach` が付いている |
| 役の定義 | 先頭の YAML か本文がない、知らないキー、`harness.type` か `harness.model` がない、`workerRole` が OFS にない値、金額や時間が 0 以下、`mcpServers` に `command` と `url` のどちらもないか両方ある |

- 段階の中で、行の先頭が「英単語: 」の行は、すべてキーとして読む。知らない単語なら不備にする。書き間違えたキーが、ただの文として見すごされるのを防ぐため。
- 知っているキーのコロンが全角、コロンのあとに空白がない、字下げされている、といった行も不備にする。
- コードブロックと HTML コメント（`<!-- -->`）の中は、見出しやキーとして読まない。

## 決めたいこと

今はない。

## 後で決めること

- 指摘の `behavior` が `null` のとき（全体にかかわる指摘など）に、実装のどこからやり直すか
- 完了条件のコマンドが動かすテストそのものを、実装役が弱める穴。レビューの観点に「テストを弱めていないか」を入れる、など（`docs/research.md` の specification gaming）
- 同じ指摘がくり返されたら、回数の上限を待たずに止めるか（`docs/research.md` の Orbi の記事）
- 不安定なテスト（同じコードで落ちたり通ったりする）の扱い
- やり直しを含めた、1 回の実行全体の予算
- 1 回のセッションの大きさの上限（トークン数）を、役の定義に書けるようにするか
- 始める前の確認（計画が承認されているか、作業ツリーがきれいか、など）
- 手順書や役の定義を、ほかのリポジトリから版を固定して参照できるようにするか（OFS の Factory Components、worker の `extends` と `params`）
- 触ってはいけないファイル（`.harness` の `protected` と `frozen`）。決まったら設定ファイルに足す
- ファイルを書き換えるたびに動かす検査（`on_edit`）と、AI が終わる前に検査を通させる仕組み（Stop フック）
- 役どうしで共通の既定値（OFS の `workerDefaults`）。決まったら設定ファイルに足す
- Claude 以外の CLI（Codex など）。`harness.type` の名前は OFS に合わせる
- PR の段階の細かい形
- 振り返り（retro）の形
- チームリーダー役の AI が部下のエージェントを呼ぶ形（オーケストレーション）と、flowsmith がレビュー役を別に立てる今の形を、どう両立させるか
- `.harness` の `lanes` を持ってくるか
- GUI

# 類似ツール調査（2026-12-17）

目的: 「計画 → 実装 → PR 作成 …」のような開発の流れを TOML / YAML で定義し、CLI から coding agent（claude -p など）を動かすツールを作る。
さらに、**人が書いた手順書（Markdown）からワークフロー定義を生成する**ところまでやりたい。
その前に、似た考えのものがどれだけあるかを調べた。

## 結論（先に）

- 「YAML でワークフローを書き、coding agent CLI を順に動かし、worktree で隔離して PR まで出す」ツールは **すでに複数ある**。
  中でも本命は **Archon**（MIT、Claude Code / Codex 対応、DAG・ループ・承認待ち・worktree・PR）。
- 一方で **「手順書 → ワークフロー定義」を主機能にしているものはほぼない**。近いのは次の 3 つだけ。
  - GitHub Agentic Workflows（`gh aw`）: Markdown + YAML frontmatter を `gh aw compile` で Actions の lock.yml に変換。ただし GitHub Actions 専用。
  - Microsoft Conductor: リポジトリ同梱の Claude skill に頼むとワークフロー YAML を書いてくれる（CLI の機能ではない）。
  - Strands Agent SOPs: `.sop.md` という Markdown 形式の手順書そのものを agent に実行させる。YAML へは変換しない。
- **TOML** で書くものは見つからなかった（全部 YAML）。
- PBT_web の `.harness` にある **retro / ratchet / 検査証（certificate）/ 差し戻し時に証拠を付ける** といった「回すたびに育つ」仕組みは、調べた範囲のツールにはほとんどない。
  ただしこれはエンジンに限った話で、スキルとしては pstack の `/correct`・`/reflect` が近いことをする（下の「中身に使うスキル集」）。

→ 差別化できそうなのは「手順書から生成」「TOML」「retro で手順書自体を育てる」の 3 点。

## 個別のツール

### Archon（coleam00/Archon）— 最有力の比較対象
- 形式: YAML。`.archon/workflows/` に置く。`nodes:` に `id` / `prompt` / `depends_on` / `when`。
- 制御: DAG（同じ層は並列）、`loop:`（`until_bash` と `max_iterations`）、`wait:`（`form: approval` で人の承認待ち）、`when:` で条件分岐、子ワークフロー。
- agent: Claude Code、Codex、Pi（各 CLI / SDK 経由）。
- worktree: 実行ごとに git worktree。PR は「push して PR を作れ」という prompt ノードで作る。`sdlc` パックで issue → PR。
- 実行方法: CLI、Web UI、Slack / GitHub / Discord など。TypeScript + Bun。MIT。スター約 2.4 万（第三者記事による）。
- 手順書 → YAML の生成: なし。
- 参考: https://github.com/coleam00/archon , https://betterstack.com/community/guides/ai/archon-ai/

### cruise（smartcrabai/cruise）
- 「YAML-driven coding agent workflow orchestrator」。plan → approve → テストを書く → 実装 → テスト → review → PR → PR 後の自動処理。
- 変数の受け渡し、条件分岐、ループ。`cruise plan "<task>"` → `cruise run`。worktree モード。
- Rust、Apache-2.0。スター 1 つと小さい（ただしコミット 1,300 以上）。
- https://github.com/smartcrabai/cruise

### Microsoft Conductor
- 形式: YAML（`workflow:` と `agents:`）。agent ごとに `model` / `prompt`（Jinja2）/ `output`（スキーマ）/ `routes`。
- 制御: 並列グループ、for-each、script step（終了コードで分岐）、human gate、ループと上限回数、`when:` 条件。
- provider: GitHub Copilot と Claude（API）。coding agent CLI を包むものではない。worktree / PR の話はない。
- Python 3.12+、MIT。同梱の Claude skill でワークフローを書かせられる。
- https://opensource.microsoft.com/blog/2026/05/14/conductor-deterministic-orchestration-for-multi-agent-ai-workflows/

### c9r-io/orchestrator
- Kubernetes 風の YAML マニフェスト。DAG、ループ、guard step、CEL で条件。Claude Code / Codex / OpenCode / Gemini CLI。
- Rust、gRPC デーモン + SQLite、MIT。**2026-09 にアーカイブ済み**。設計の参考にだけ。
- https://github.com/c9r-io/orchestrator

### Vibestrate
- YAML の Flow（plan → architect → implement → validate → review → fix → verify）。実行ごとに worktree。
- `step kind: approval-gate` や `policies.requireApprovalAtStages` で承認。全ての作用を「Action Broker」で許可・拒否・承認待ちに振り分ける。初期段階。
- https://vibestrate.pages.dev/docs/glossary

### GitHub Agentic Workflows（gh aw）
- Markdown 本文（指示）+ YAML frontmatter（設定）を `gh aw compile` で GitHub Actions の `.lock.yml` に変換。
- 「手順を Markdown で書く → 機械用の定義にコンパイル」という発想は今回にいちばん近い。ただし GitHub Actions 上で動かす前提。
- https://github.github.com/gh-aw/introduction/overview/

### Strands Agent SOPs
- `.sop.md` という Markdown の手順書形式。agent が仕様を読み、自然文から SOP を書ける。
- 手順書を「そのまま実行する」派。決まった順番を機械で強制する仕組みはない。
- https://strandsagents.com/blog/introducing-strands-agent-sops/

### 仕様駆動（SDD）系: Spec Kit / Kiro / BMAD / OpenSpec
- spec → plan → tasks → implement をスラッシュコマンドやテンプレートで進める。順番は agent と人が守る前提で、ワークフローエンジンではない。
- 「計画」段の中身（計画書の形）の参考にはなる。
- https://dev.to/willtorber/spec-kit-vs-bmad-vs-openspec-choosing-an-sdd-framework-in-2026-d3j

### その他
- Claude Code プラグイン型（ragaa07/claude-workflows、shinpr/claude-code-workflows、stellars-claude-code-plugins など）: Claude Code の中で流れを進める。無人で `claude -p` を回すものではない。
- 一覧: https://github.com/bradAGI/awesome-cli-coding-agents , https://www.augmentcode.com/tools/open-source-agent-orchestrators
- 設計の考え方: 手順書を prompt に貼るのではなく、まず機械で検査できるマニフェストにして、人がレビューし CI で検証する（https://dev.to/devtocash/ai-runbook-automation-turn-markdown-runbooks-into-safe-agent-tools-17gh）。

## 比較表

| | 形式 | agent CLI | worktree | PR | 承認待ち | ループ | 手順書→定義 | 状態 |
|---|---|---|---|---|---|---|---|---|
| Archon | YAML (DAG) | Claude Code, Codex, Pi | ○ | ○ (prompt) | ○ | ○ | × | 活発・MIT |
| cruise | YAML | jcode, 任意 CLI | ○ | ○ | ○ | ○ | × | 小規模・Apache-2.0 |
| Conductor | YAML | Copilot, Claude API | × | × | ○ | ○ | △ (skill) | MIT |
| c9r orchestrator | YAML (K8s 風) | 主要 CLI 全般 | ? | ? | ○ | ○ | × | アーカイブ |
| Vibestrate | YAML | ? | ○ | ? | ○ | ○ | × | 初期段階 |
| gh aw | MD + YAML | Copilot ほか | Actions 上 | ○ | ? | ? | ○ (compile) | GitHub 公式 |
| PBT_web `.harness` | JSON + TOML | claude | ○ | ○ | 計画承認 | 差し戻し最大 3 回 | × | 自作 |

○ = ある、× = ない、△ = 一部、? = 調べた範囲では不明。数字や状態はページの記述のまま（未検証）。

## Warp Factories / Open Factory Spec（2026-12-17 追加）

ユーザーが見つけた資料（Warp のドキュメント「Factory definition as code」）。Warp Factories は 2026-08-18 に発表され、今も Early Access。定義の形式は、2026-12-10 に MIT ライセンスの Open Factory Spec（OFS）として公開された（Warp のブログ記事「Introducing the Open Factory Spec」の日付）。今回調べた中で、flowsmith にいちばん近い。

- **形式**: `factory.yaml`（YAML）が入口。役ごとの定義は `workers/<name>/worker.md` で、先頭に YAML で設定、本文に指示文を書く。TOML は使っていない。
- **段階と役**: `blueprint` に段階（stage）を並べ、各段階を受け持つ worker を名前で指す。段階には指示文、`inputs` / `outputs`（文章で書く約束）、`gates`（人への質問）、`to`（次の段階。条件は文章の `when`）を書く。
- **モデル**: `workerDefaults` で既定を決め、worker ごとに `model` か `harness`（`oz` / `claude` / `codex` / `pi`）で上書きする。`routers/*.yaml` で、作業の内容に応じてモデルを振り分けられる。
- **スキル**: `skills/` に共有のもの、`workers/<name>/skills/` にその役だけのものを置く。別のリポジトリのスキルを YAML で参照し、コミットで固定できる。
- **育てる仕組み**: `scorers` は実行の一部を抜き出して採点する。`selfImprovement` は、不合格の採点をもとに定義の変更を PR で提案する。`benchmarks` は設定（モデルなど）を同じ課題で比べる。
- **検証**: JSON Schema を公開していて、知らないキーは拒否する。検証用のスクリプトもある。
- **合否の決め方**: このページを見る限り、次の段階へ進むかどうかは、文章の条件（`when`）を AI（foreman）が判断する。人への質問（gate）はある。コマンドの終了コードなどで機械が決める完了条件は見当たらなかった。
- **動かす場所**: Warp のクラウド（自前のマシンで動かすこともできる）。
- https://docs.warp.dev/factories/factory-as-code/ , https://www.warp.dev/open-source/open-factory-spec , https://www.warp.dev/blog/introducing-the-open-factory-spec-an-open-specification-for-software-factories

### Warp の X の投稿と、部品の版の管理（2026-12-17 追加）

ユーザーが見つけた Warp の X の投稿: https://x.com/warpdotdev/status/2133242735301624113

- X のページは自動では読めなかった（402 で拒否された）。投稿 ID から、投稿日時は 2026-12-16 16:47（UTC）とわかる。
- Warp のブログで同じ日付の記事は「Package management for factory components」（2026-12-16）だけ。投稿はこの記事の告知だと思われるが、投稿の本文では確かめていない。
- 記事の中身（Warp 自身の説明）:
  - OFS に、部品（blueprint と worker）の依存の管理を足した「Factory Components」。版の付いた共有の部品を参照できる。
  - 版の追い方は 3 つ: いつも最新を追う、メジャー版だけ追う、特定の版に固定する。
  - 共有の部品を使いながら、モデルや指示文の一部だけを上書きできる。上書きしても、元の部品の更新は受け取れる。共有から切り離して、自分で持つこともできる。
  - Warp が用意した部品（https://github.com/warpdotdev/factory-components ）を、新しい factory の既定にする。
  - これからの予定として、採点役（scorer）、実行環境（runner）、モデルの振り分け、スキルも共有できるようにする、と書いている。
  - 合否の決め方、手元で動かすかクラウドで動かすかには触れていない。
- flowsmith への示唆: 手順書や役の定義を、スキルと同じように、ほかのリポジトリから版を固定して参照できるようにする案がある。OFS の worker にはすでに `extends`（共有の worker を版付きで継承）と `params`（指示文の一部の上書き）がある。
- https://www.warp.dev/blog/package-management-for-factory-components

### OFS に足りない点を挙げた記事（競合の見方）

Orbi（flowsmith に近い製品を作っている競合）による記事「Warp Factories: what the Open Factory Spec leaves out」（2026-12-13）。競合の立場から書かれている点に注意する。OFS 0.1 に足りない点として、次を挙げている。

- PR をいつマージしてよいかを書く欄がない。
- レビューを何回まで回すかの上限がない（ループに回数の数え方がない）。
- 同じ指摘がくり返されたときに止める決まりがない。
- 終わり方が「end」と人への質問しかない。
- リリースの扱いがない。
- コマンドで確かめる条件がない。段階の移り方は文章の条件（`when`）で、モデルが判断する。終了コードで決める案は、OFS のリポジトリの Issue #2 で出ているだけ。
- そのほか、Warp Factories の定義ファイル（`v1alpha1`）と OFS 0.1 には互換がなく、例の 22 個がすべて OFS 0.1 の検証に通らない、と書いている。

flowsmith との関係:
- コマンドで確かめる完了条件と、やり直しの回数の上限は、flowsmith の手順書の下書き（`docs/format.md`）にすでに入れている。
- 同じ指摘がくり返されたら止める、は入れていない。後で決めることに足す価値がある。
- PR のマージは、flowsmith ではしない（人が決める）。
- https://orbi.build/blog/warp-open-factory-spec/

### まだ読んでいない Warp の記事

retro（振り返り）の形を決めるときに読む。

- 「Using LLM-as-a-judge to score and improve your software factory」（2026-12-08）: https://www.warp.dev/blog/using-llm-as-a-judge-scoring-to-measure-your-software-factory
- 「How to build a software factory that self-improves」（2026-12-09）: https://www.warp.dev/blog/build-self-improving-software-factory
- 「Software factories vs. agent teams: how to choose」（2026-12-08）: https://www.warp.dev/blog/software-factories-vs-agent-teams-explained

## 専門の言葉と、近い分野（pstack の reframe で整理、2026-12-17 追加）

flowsmith が解こうとしている問題は、次の 3 つのどれかとして読める。

- 流れを回す仕組み（durable execution）: 難しいのが順番、やり直し、途中からの再開なら、これ。
- AI の「できた」を信じずに確かめる仕組み（quality gate）: 難しいのが合否の決め方と、レビューの独立なら、これ。
- 各 AI に何を見せるかの設計（コンテキストエンジニアリング）: 難しいのが渡すものと、先の段階を見せないことなら、これ。

ここまでに決めたことは、合否をだれが決めるかとレビューの独立が中心で、順番は AI にまかせた。そのため、2 つ目として読むのがいちばん近い。

### 言葉（flowsmith の作り方を大きく変えそうな順）

1. **specification gaming（仕様の抜け道）**: 書かれた目標の文字どおりには合うが、本当に望んだ結果になっていない振る舞い。完了条件を AI が書き、別の AI がそれを通そうとする所に当たる。https://deepmind.google/discover/blog/specification-gaming-the-flip-side-of-ai-ingenuity/
2. **quality gate（品質ゲート）**: 条件の集まりで、コードが通るか落ちるかを決める。完了条件と、合否を flowsmith が決める所に当たる。https://docs.sonarsource.com/sonarqube-server/quality-standards-administration/managing-quality-gates/introduction-to-quality-gates.md
3. **separation of duties（職務の分離、four eyes）**: 1 つの仕事を 1 人で完結させない。レビューを別の役にする所に当たる。https://en.wikipedia.org/wiki/Separation_of_duties
4. **LLM-as-a-judge と、その偏り**: LLM に採点させる手法で、置いた順番、長さ、自分びいきの偏りがあると報告されている。レビュー役に当たる。https://arxiv.org/abs/2306.05685
5. **layout / functionary / link metadata（in-toto）**: 手順と、各手順をだれが行ってよいかを決めたファイルが layout。各手順の証拠（link）を、最後に検証者が照らし合わせる。手順書、役、検査証に当たる。https://github.com/in-toto/docs/blob/master/in-toto-spec.md
6. **jidoka と andon（自働化とアンドン）**: 異常を見つけたらすぐ止め、知らせる。やり直しの上限で止めて人に渡す所に当たる。https://global.toyota/en/company/vision-and-philosophy/production-system/
7. **design by contract（事前条件と事後条件）**: 始める前に満たすべき条件と、終わったあとに保証する条件。渡すものと完了条件に当たる。https://www.eiffel.org/doc/solutions/Design_by_Contract_and_Assertions
8. **orchestrator-workers（指示役と作業役）**: 中心の LLM が仕事を分け、作業役に配る。完了条件を書く「AI の指示役」に当たる。https://www.anthropic.com/research/building-effective-agents
9. **durable execution（壊れても続きから）**: 途中で落ちても、続きから再開できる。`.harness` の `--from` と、`runs/` に当たる。https://temporal.io/blog/what-is-durable-execution
10. **hermeticity（密閉）**: 道具や依存の版を固定し、同じ入力なら同じ結果にする。`skills-lock.json` やモデルの版の記録に当たる。https://bazel.build/basics/hermeticity
11. **first pass yield（一発合格率）**: 手直しなしで通った割合。振り返り（retro）で見る数に当たる。https://en.wikipedia.org/wiki/First_pass_yield

### 同じ形の問題を解いた分野

- **ソフトウェアの供給網の安全（in-toto、SLSA）**: 手順と担当を前もって宣言し、各手順の証拠を残し、最後に照らし合わせる形は、手順書・役・検査証にそのまま重なる。ただし in-toto は終わったあとに確かめるだけで、差し戻しはしない。署名と鍵は、手元で 1 人で使うには重い。
- **製造の品質管理（トヨタ生産方式）**: 品質を工程の中で作り込む、異常で止める、知らせる、一発合格率で工程を直す。ただし工場は同じ物をくり返し作るが、開発の課題は毎回違う。率は課題の種類ごとに見る必要がある。
- **金融などの承認（職務の分離）**: 作った人は自分で承認しない。確かめる人には作った物だけを見せる。だれが何を承認したかを残す。ただし人どうしで防ぎたいのは「なれ合い」だが、AI どうしで問題になるのは、同じ作りのモデルが同じ見落としをすること。分けるべきなのは、モデルの種類と見せる材料。

### まだ話していないが、気にしたほうがよいこと

- 完了条件を書く AI と、通そうとする AI のなれ合い（specification gaming）。承認したあとの完了条件を固定する、テストのファイルを実装役が弱めていないかを見る、など。
- 不安定なテスト。同じコードで落ちたり通ったりするテストは、むだな差し戻しを生む。
- やり直しを含めた、1 回の実行全体の予算。役ごとの上限（`budgetUsd`）しかまだない。
- 手順書を直したときの効き目の測り方。AI の結果は毎回ぶれるので、同じ課題を何回か回して比べる必要がある（OFS の benchmarks）。
- 始める前の確認（事前条件）。計画が承認されているか、作業ツリーがきれいか、など。

## 中身に使うスキル集（2026-12-17 追加）

各段階の中身は自分で書かず、既存のスキルを使いたい（ユーザーの希望）。どちらもワークフローエンジンではないが、flowsmith と重なる部分が大きいので記録する。

### pstack（cursor/plugins、作者 poteto）
- 入口は `/poteto-mode`。作業に合う playbook（`playbooks/*.md`、1 本 10〜25 行の手順）を選び、その手順を todo にそのまま写して進める。手順の中で architect / swarm / arena / interrogate / tdd などのスキルを使う。
- playbook は 22 本ある。feature、bug fix、refactoring、opening a PR、babysit（PR を見張る）、autopilot（PR をマージまで回す）など。
- スキルはどれも、人がスラッシュコマンドで始める前提になっている（`disable-model-invocation: true`）。エージェントは SKILL.md を Read して、それに従う。サブエージェントには、最初に `worker.md` を読ませて規則を渡す。
- `/reflect` は 1 回の作業から教訓を出し、人が承認してからスキルを直す。`/correct` は、同じ種類のミスが 2 回起きたら検査や型で防ぐ。eval playbook は、スキルの変更を盲検で比べる。`.harness` の retro / ratchet / eval と目的が重なる。
- 順番を守るのも合否を決めるのもエージェント自身で、外から機械で止める仕組みはない。

### Matt Pocock skills（mattpocock/skills）
- 計画は `grill-with-docs` → `to-spec` → `to-tickets`。実装は `implement-spec` で、チケットごとに worktree でサブエージェントを立て、中で `tdd` を使い、統合ブランチにまとめてから `code-review` をかける。PR は `pr`、振り返りは `retro`。
- `loop-me`（作りかけ）は、質問を重ねてワークフローの仕様を `workflows/*.md` に書き、そのファイルを正本として扱う。
- 流れを進めるスキルは人が始める前提になっている。`tdd`、`code-review`、`pr` はエージェントからも呼べる。
- `writing-for-agents` は、エージェントが読む文書の書き方をまとめたもの。手順ごとに完了条件を置く。後の手順が見えると早く終わらせたくなるので、必要なら文脈の境目（サブエージェントや引き継ぎ）で分ける。

### 調査結果への影響
- 手順書（playbook）そのものは pstack や Matt のスキルにもある。flowsmith に残る差は、手順書を機械で回すこと、合否を機械が外から決めること、その記録（検査証）の 3 つになる。

## 形式検証とテストの使い分け（2026-12-24 追加）

- **pstack**: `/create-formal-verification-skill` は、壊れると利用者が困り、テストがほとんど届かない約束を 1 つ選んで検証する。悪い順番で起きうるかは TLA+ が既定。コードがどんな入力でも正しいかは、コードの上で動く検証器を使い、なければ関数を手で写したモデルではなく、本物のコードを自動生成の入力で試す。どんな大きさでも成り立つ必要があり、範囲を区切るのでは足りないときに証明を使う。わざと壊した版で落ちることを必ず見せる。https://github.com/cursor/plugins/blob/main/pstack/skills/create-formal-verification-skill/SKILL.md
- **pstack の `/statechart`**: TLA+ のモデルと Lean の証明を図にする。Lean では `sorry`、`native_decide`、独自の前提を不合格にし、`propext`、`Classical.choice`、`Quot.sound` だけを認める。https://github.com/cursor/plugins/blob/main/pstack/skills/statechart/SKILL.md
- **AWS の Cedar**: Lean で証明するのはモデルで、本物は Rust。両方に同じ入力を大量に渡して結果を比べる。証明の作業で 4 件、自動生成のテストで 21 件のバグを見つけた。https://arxiv.org/html/2407.01688v1
- **MongoDB**: 動かした記録を TLA+ の仕様と照らし合わせる試みは、約 10 週間かけてうまくいかなかった。仕様からテストを 4,913 件作るやり方はうまくいき、分岐をすべて通った（手書きのテストでは 21%）。https://mongodb.com/blog/post/engineering/conformance-checking-at-mongodb-testing-our-code-matches-our-tla-specs
- **手元で試したこと**: TLC 1.7.4 は、守るべきことが破れると終了コード 12、守られていれば 0 で終わる。Lean 4.34.1 は、`sorry` のある証明でも、独自の前提を使った証明でも 0 で終わる。`#print axioms` には、それぞれ `sorryAx` と前提の名前が出る。

## AI にまかせるか、仕組みで仕切るか（2026-12-17 追加）

「1 つの AI に手順書全体をまかせる（A）」か「flowsmith が段階ごとに区切って仕切る（B）」かは、世の中でも議論が続いている。
- Anthropic「Building effective agents」（2024-12）: 順番をコードが決めるものを workflow、モデルが決めるものを agent と呼び分ける。決まった作業には workflow の予測しやすさ、柔軟さが要る作業には agent。まず一番単純な形から始めるよう勧めている。https://www.anthropic.com/engineering/building-effective-agents
- まかせる派（bitter lesson）: 2024 年に専用の流れが必要だったことが、2026 年には 1 つのプロンプトでできる（Phil Schmid）。今のハーネスの多くは次の世代のモデルに吸収される（Lee Han Chung、2026-05）。https://www.philschmid.de/agent-harness-2026 , https://leehanchung.github.io/blogs/2026/05/08/hidden-technical-debt-agent-harness/
- 仕組み派: 改善の余地の多くはモデルの外側の仕組み（ハーネス）にある（Addy Osmani）。https://addyosmani.com/blog/agent-harness-engineering/
- 文脈の長さ: 入力が長くなるほど、簡単な作業でも性能が不安定になる（Chroma「Context Rot」、2025-07、18 モデル）。B が段階ごとにセッションを分ける根拠になる。https://research.trychroma.com/context-rot
- 複数エージェント: Cognition は「文脈を共有できない分け方は避ける」と主張し（2025-06）、Anthropic は調べもの用途で複数エージェントが単体より良かったと報告している。違いは作業の形によるもので、コードは部品が密につながっているので分けにくい、という読み方が多い。https://cognition.ai/blog/dont-build-multi-agents , https://www.anthropic.com/engineering/multi-agent-research-system

## 最初に挙げた問いの行き先（2026-12-21 更新）

調べ始めたときに挙げた 4 つの問いは、次のようになった。理由は `docs/decisions.md` にある。

1. **作るか、乗るか**: Archon には乗らず、自分たちで作る。CLI は Go で書く（決めたこと「CLI は Go で作る」）。
2. **定義の形式**: YAML。役の定義は OFS の `worker.md`（先頭が YAML）の形を借りる。設定ファイルも YAML。
3. **手順書の形**: 見出しと「キー: 値」の行に決まりを設けて、機械で読む（gh aw 型）。それ以外の文は AI への指示になる。
4. **`.harness` から何を持ってくるか**: 一部が決まった。
   - 取り込んだ: 差し戻しに証拠を付ける、検査証（実行の記録 `runs/`）、完了条件の JSON（`accept` は `checks` に改名）、進み具合の JSON、レビューの指摘の JSON
   - まだ: retro / ratchet、protected / frozen、lanes

これから決めることは、`docs/format.md` の「決めたいこと」と「後で決めること」にまとめている。

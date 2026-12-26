// [INPUT]: 根命令分发和公开参数。
// [OUTPUT]: 完整命令帮助及退出码。
// [POS]: 交互与脚本共用命令目录。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package cli

import "fmt"

// usage 向错误输出写入 CLI 使用说明与退出码语义。
func (command Command) usage() {
	fmt.Fprint(command.Stderr, `Cairn — an event-sourced coding agent

快速开始:
  cairn              交互界面（未配置时进入配置向导；已配置时进入单任务运行）
  cairn run <task>   非交互运行一个任务
  cairn assistant    个人助手。输入 cairn assistant --help 查看问答、续聊和模型准入。

AGENTS.md 规约:
  编码运行自动读取 Cairn 用户配置目录及工作区内可见的 AGENTS.md；项目规则优先于用户全局规则。
  子目录规则仅适用于所在目录及后代。
  文件修改从下一次新运行生效；恢复运行沿用开始时的规约。

Usage:
  cairn run <task> [--workspace <path>] [--state-dir <path>] [--config <path>] [--base-url <url>] [--model <name>] [--api-key-env <name>] [--max-turns <n>] [--max-tool-calls <n>] [--max-input-tokens <n>] [--max-output-tokens <n>] [--max-wall-time <duration>] [--max-cost-usd <n>] [--trial-activation] [--new-session] [--json]
  cairn resume <run-id> [--approve <fingerprint> | --deny <fingerprint> | --resolve <op-id>=<verdict> --note <text> --evidence <ref> | --abort-run --reason <text>] [--trial-activation] [--json]
  cairn inspect [--workspace <path>] [--state-dir <path>] [--config <path>] [--trial-activation] [--events] [--json] <run-id>
  cairn runtime-host service run <task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path> [--config <path>]
  cairn runtime-host service run-goal <task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path> --goal-handoff <file> --sequence-digest <digest> [--config <path>]
  cairn runtime-host service supervise --workspace <path> --state-dir <path> --task <id:revision:workflow:definition-revision> [--task ...] [--config <path>] [--timeout <duration>] [--check-only]
  cairn runtime-host service stop <control-id> --workspace <path> --state-dir <path> [--expect-slot <n>]
  cairn runtime-host recovery status <run-id> --operation <id> (--started-hash <sha256> | --locate-start) --workspace <path> --state-dir <path> [--json]
  cairn runtime-host service wait <host-id> --workspace <path> --state-dir <path> --timeout <duration> [--json]
  cairn runtime-host service status <host-id> --workspace <path> --state-dir <path> [--expect-slot <n> | --readback-slot <n> [--config <original-path>]] [--json]
  cairn runtime-host attend --workspace <path> --state-dir <path> [--config <path>]
  cairn runtime-host run <task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn inspect --host-observation [--operation-id <id> --started-event-hash <hash>] [scope flags] [--json] <run-id>
  cairn evidence [--workspace <path>] [--state-dir <path>] [--config <path>] [--json] <run-id>
  cairn doctor [--workspace <path>] [--state-dir <path>] [--trial-activation]
  cairn memory capture --run <run-id> [--ttl <duration>] [--supersedes <candidate-id>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory review-task <task-id> --task-revision <n> --criterion-id <id> --workspace <path> --state-dir <path> [--check-digest <sha256:...> | --show-digest <sha256:...>] [--json]
  cairn memory recall [--limit <n>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory explain [--task-digest <sha256>] [--outcome <value>] [--failure-class <value>] [--trusted-verification any|required|not_required] [--created-from <UTC-RFC3339>] [--created-until <UTC-RFC3339>] [--limit <n>] [--precision compact|trace] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory inspect [--workspace <path>] [--state-dir <path>] [--config <path>] [--json] <candidate-id>
  cairn memory revoke --reason evidence_invalid|human_request [--workspace <path>] [--state-dir <path>] [--config <path>] [--json] <candidate-id>
  cairn memory consolidate [--min-support <n>] [--ttl <duration>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory reject --reason insufficient_evidence|human_request [--workspace <path>] [--state-dir <path>] [--config <path>] <derived-id>
  cairn memory candidate create --source-derived <id> --source-consolidation <id> --baseline-fingerprint <sha256> --max-prompt-tokens <n> --max-summary-bytes <n> --inventory-percent <n> --reserve-percent <n> [--eval-set-fingerprint <sha256>] [--ttl <duration>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn benchmark run --local-config <yaml> [--task <id> ...] [directory overrides] [--prepare-only] [--json]
  cairn benchmark experience-source <task-id> --criterion-id <id> --task-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn benchmark recall-experience <query> --source <source.json> [--source <source2.json> ...] --workspace <path> --state-dir <path> [--config <path>] [--show-statement] [--json]
  cairn benchmark prepare-experience <task-id> --criterion-id <id> --task-revision <n> --cases <manifest.json> --evaluator <local-file> --advice <local-file> --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn benchmark experience-review-sheet --plan <plan.json> --expect-plan-sha256 <sha256:...> [--arm baseline|variant] [--progress <sheet-or-arm.json>] [--json]
  cairn benchmark experience-review-sheet --plan <plan.json> --expect-plan-sha256 <sha256:...> --mask-key <private.json> --expect-mask-key-sha256 <sha256:...> --progress <masked.json>
  cairn benchmark prepare-experience-observations --plan <plan.json> --expect-plan-sha256 <sha256:...> (--review-sheet <filled.json> | --baseline <baseline.json> --variant <variant.json>) [--json]
  cairn benchmark compare-experience --plan <json> --expect-plan-sha256 <sha256:hex> (--observations <json> | --review-sheet <filled.json> | --baseline <json> --variant <json>) --workspace <path> --state-dir <path> [--config <path>] [--case-results] [--decision-errors] [--json]
  cairn benchmark freeze-eval-set --local-config <yaml> --policy-profile-id <id> --suite-max-wall <duration> --comparator-version <label> --out-dir <dir> --max-prompt-tokens <n> --max-summary-bytes <n> --inventory-percent <n> --reserve-percent <n> [--task <id> ...] [--attempts-per-task <n>] [--cairn-root <path>] [--json]
  cairn memory candidate reject --reason insufficient_evidence|evaluation_failed|safety_violation|human_request [--cooldown <duration>] [--workspace <path>] [--state-dir <path>] [--config <path>] <candidate-id>
  cairn memory candidate invalidate [--workspace <path>] [--state-dir <path>] [--config <path>] <candidate-id>
  cairn memory candidate expire [--workspace <path>] [--state-dir <path>] [--config <path>] <candidate-id>
  cairn memory candidate inspect [--workspace <path>] [--state-dir <path>] [--config <path>] [--json] <candidate-id>
  cairn memory candidate evaluate --candidate <id> --local-config <yaml> --eval-set <json> --lease <json> --policy <json> --max-prompt-tokens <n> --max-summary-bytes <n> --inventory-percent <n> --reserve-percent <n> [--dry-run] [--cairn-root <path>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory candidate evidence --candidate <id> --eval-set <json> --suite-state-dir <dir> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory candidate promote --candidate <id> --approver <label> --approval-nonce <sha256> --approval-fingerprint <sha256> --suite-state-dir <dir> --max-prompt-tokens <n> --max-summary-bytes <n> --inventory-percent <n> --reserve-percent <n> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory promotion activate --version <id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory promotion rollback --reason insufficient_evidence|evaluation_failed|safety_violation|human_request [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory promotion list [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn memory telemetry [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn benchmark run --local-config <path> [--task <id>] [--attempts <n>] [--manifest <path>] [--config <path>] [--prepare-timeout <duration>] [--prepare-proxy <url>] [--results-dir <path>] [--workspaces-dir <path>] [--state-dir <path>] [--private-dir <path>]
  cairn check-provider [--workspace <path>] [--config <path>] [--state-dir <path>] [--probe-tools] [--json]
  cairn provider list [--json]
  cairn provider presets [--workspace <path>] [--config <path>] [--json]
  cairn provider presets save <name> --base-url <url> --model <name> --api-key-env <name> [--admission optional|required] [--overwrite] [--workspace <path>] [--json]
  cairn provider presets remove <name> [--workspace <path>] [--config <path>] [--json]
  cairn provider presets show <name> [--workspace <path>] [--config <path>] [--json]
  cairn provider use <name> [--workspace <path>] [--config <path>] [--json]
  cairn mcp list [--workspace <path>] [--config <path>] [--json]
  cairn mcp login <server> [--workspace <path>] [--config <path>] [--timeout <duration>] [--json]
  cairn mcp logout <server> [--workspace <path>] [--config <path>] [--json]
  cairn skills list [--workspace <path>] [--shared] [--json]
  cairn skills show <name> [--workspace <path>] [--shared] [--json]
  cairn skills inspect-source <local-directory> [--compare-content-package | --require-text-resource <path> ...] [--json]
  cairn skills install <local-directory> [--workspace <path>] [--scope workspace|user] [--json]
  cairn skills remove|enable|disable <name> [--workspace <path>] [--scope workspace|user] [--json]
  cairn template list [--root <path>] [--json]
  cairn template show <name> [--root <path>] [--json]
  cairn template render <name> [--root <path>] [--param name=value]...
  cairn package inspect <dir> [--json]
  cairn package install <dir> [--root <path>] [--json]
  cairn package list [--root <path>] [--json]
  cairn package enable|disable <name> [--root <path>]
  cairn session list|tree [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn session show <run-id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn session context <run-id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn session context-turns <run-id> [--before-seq <seq>] [--limit <n>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn session context-inspect <run-id> [scope flags] [--json]
  cairn session recall <run-id> <query> [--source task|assistant] [--before-seq <seq>] [--limit <n>] [scope flags] [--json]
  cairn session recall <run-id> <query> --chain [--source task|assistant] [--cursor-run <run-id> --before-seq <seq>] [--limit <n>] [scope flags] [--json]
  cairn session compact <run-id> [--preview] [scope flags] [--json]
  cairn session compact <run-id> --preview [--before-seq <seq> | --keep-last <n>] [scope flags] [--json]
  cairn session compact <run-id> --preview --range <first-close-seq:last-close-seq> [scope flags] [--json]
  cairn session compact <run-id> --range <first-close-seq:last-close-seq> --first-hash <hash> --last-hash <hash> [scope flags] [--json]
  cairn session compact <run-id> --through-seq <seq> --event-hash <hash> [scope flags] [--json]
  cairn session pin <run-id> <text> [scope flags] [--json]
  cairn session pins <run-id> [scope flags] [--json]
  cairn session unpin <run-id> <pin-id> [scope flags] [--json]
  cairn session snapshot <run-id> [--at <sequence> --event-hash <hash>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn session fork --from <run-id> <task> [run flags] [--json]
  cairn session continue [--from <run-id>] <task> [run flags] [--json]
    用 cairn run <task> --new-session 明确启动可续跑的会话。
  cairn session side start <source-run> <question> [--at <sequence> --event-hash <hash>] [scope flags] [--json]
  cairn session side ask <side-id> <prior-run> <question> [scope flags] [--json]
  cairn session side resume|show <side-id> <run> [scope flags] [--json]
  cairn session side abort <side-id> <run> <reason> [scope flags] [--json]
  cairn session side history <side-id> [scope flags] [--json]
  cairn session side list [scope flags] [--json]
  cairn session side merge-preview <side-id> <side-run> <target-run> [scope flags] [--json]
  cairn session side merge <side-id> <side-run> <target-run> --source-event-hash <hash> --excerpt <text> [--excerpt <text>] [scope flags] [--json]
  cairn session side merge-status <target-run> <receipt-id> [scope flags] [--json]
  cairn task create <goal> --accept <condition> [--check <id>] [--autonomous --rework-attempts <n>] [scope flags] [--json]
    Instead of --autonomous, optionally supply all five source flags exactly once:
    --issue-repository fxbin/cairn --issue-repository-id 1339594836 --issue <number> --issue-id <id> --issue-revision <sha256:...>
    Operator-provided metadata only; no fetch, execution, verification or authorization.
  cairn task list [--limit <n>] [--cursor <cursor>] [scope flags] [--json]
  cairn task get <task-id> [--memory-status] [scope flags] [--json]
  cairn task context <task-id> [scope flags] [--json]
  cairn task plan <task-id> [--expected-revision <n>] [--max-model-requests <n>] [--projected-base <sha>] [scope flags] [--json]
  cairn task planner-review <task-id> <proposal.json> --task-revision <n> [scope flags] [--json]
    Proposal: {"suggestions":[{"phase":"analysis","goal":"...","checkpoint":"..."}]}
  cairn task build-goal-sequence <goal-task-id> --task-revision <n> [--handoff] (--item <criterion:task:task-revision:definition-revision> ... | --match-plan <task:task-revision:definition-revision> ...) --workspace <path> --state-dir <path> [--config <path>]
  cairn task export-goal-handoff <goal-task-id> <ordered.json> --task-revision <n> --workspace <path> --state-dir <path> [--config <path>]
  cairn task resume-goal-handoff <handoff.json> [--locate-prepared | --start-arguments | --progress | --criteria [--require-covered] | --check-remaining | --refresh-checkpoint] --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task review-goal-next <handoff.json> --workspace <path> --state-dir <path> [--evaluate-predecessor-memory [--expect-memory-review <sha256:...>] | --show-memory-guidance --expect-memory-review <sha256:...>] [--memory-criterion <id>] [--predecessor-handoff <previous.json>] [--config <path>] [--json]
  cairn task draft-goal-next-batch <accepted-handoff.json> --max-model-requests <n> [--limit <1..8>] --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task prepare-goal-next <handoff.json> --task-id <id> --sequence-digest <sha256:...> --plan-digest <sha256:...> --config-fingerprint <sha256:...> --workspace <path> --state-dir <path> [--expect-memory-review <sha256:...>] [--config <path>] [--json]
  cairn task goal-fanout-preview <manifest.json> [--json]
  cairn task start-goal-next <task-id> --goal-handoff <file> --sequence-digest <sha256:...> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task review-prepared-goal-worker-memory <handoff.json> (--predecessor-handoff <file> | --replanned-from <file>) --memory-criterion <id> --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task start-goal-next-with-memory <task-id> --goal-handoff <file> --sequence-digest <sha256:...> --revision <n> --workflow-id <id> --definition-revision <n> (--predecessor-handoff <file> | --replanned-from <file>) --memory-criterion <id> --expect-memory-reference <sha256:...> --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task replan-goal-sequence <handoff.json> [--extend-accepted] (--item <criterion:task:task-revision:definition-revision> ... | --match-plan <task:task-revision:definition-revision> ...) --workspace <path> --state-dir <path> [--config <path>]
  cairn task goal-criteria <goal-task-id> <ordered.json> --task-revision <n> [--require-covered] --workspace <path> --state-dir <path> [--config <path>] [--json]
  cairn task goal-progress <goal-task-id> <ordered.json> --task-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--resume-from <previous.json>] [--json]
  cairn task next-preview <goal-task-id> <ordered.json> --task-revision <n> --workspace <path> --state-dir <path> [--resume-from <previous.json>] [--json]
    Ordered file: {"candidates":[{"task_id":"...","criterion_id":"...","plan":{"task_revision":1,"definition_revision":1,"digest":"sha256:..."}}]}
    Read-only. Uses your ordering; does not run any task or declare the goal complete.
  cairn task save-plan <task-id> --task-revision <n> --plan-digest <sha256:...> [--expected-revision <n>] [--max-model-requests <n>] [--projected-base <sha>] [scope flags] [--json]
  cairn task plan-ready <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> [--projected-status] [scope flags] [--json]
    --projected-status: require a saved projected plan. Success means a local match only;
    no remote identity verification, run view creation or execution. Projected plans are review-only.
  cairn task plan-admission <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> [scope flags] [--json]
  cairn task prepare-reviewed-plan <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --config-fingerprint <sha256:...> [scope flags] [--json]
  cairn task run-reviewed-plan <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --config-fingerprint <sha256:...> [scope flags] [--json]
  cairn task delivery-check <task-id> --head <full-sha1> --expect-seq <workflow-sequence> [--projected-base <full-sha1>] [scope flags] [--json]
    Read-only: compare a reviewed task at human acceptance with a clean, local single-parent candidate.
    Requires /usr/bin/git with --no-lazy-fetch, a standard SHA-1 clone and a v2 index.
    Up to 2048 workspace entries, 4 MiB per file, 16 MiB total (24 MiB with --projected-base).
    No untracked/ignored inputs, links or filters. Projected mode checks that excluded files
    are currently absent and their committed entries unchanged from the specified parent.
    Reports current materialization only; does not prove historical HEAD or grant acceptance.
    Optional offline Issue binding: --issue-repository fxbin/cairn --issue <n> --issue-revision <sha256:...>
    --task-revision <n> --plan-digest <sha256:...> [--expect-binding <sha256:...>], without --projected-base.
    Add both --issue-repository-id 1339594836 and --issue-id <database-id> and require --expect-binding
    to recheck current public Issue metadata anonymously. No proof of prior content or a PR link.
  cairn task issue-plan-check <task-id> --workspace <path> --state-dir <path> --task-revision <n>
    --definition-revision <n> --plan-digest <sha256:...> --issue-repository fxbin/cairn
    --issue-repository-id 1339594836 --issue <n> --issue-id <id> --issue-revision <sha256:...> [--config <path>] [--json]
    Anonymously recheck current public Issue metadata against an unassigned task and its saved plan.
    Exit 0 for source_metadata_matches_plan, 4 for stale or blocked. No execution or approval.
  cairn task issue-observe --issue <n> [--json]
    Anonymously reads public fxbin/cairn Issue metadata only. No content proof, task creation or approval.
  cairn task pr-ci-observe --pr <n> --run <n> --expect-head <full-sha1> [--json]
  cairn task pr-ci-observe --pr <n> --run <n> --expect-head <full-sha1> --check-runs --expect-base <full-sha1> --expect-attempt <n> [--premerge] [--checkout-catalog [--checkout-evidence]] [--json]
    Read anonymous public check-run links only; does not verify checkout identity or authorize approval/merge.
    --checkout-catalog also compares the complete four-entry artifact catalog against attempt 1 job steps.
    With --checkout-catalog --json, --checkout-evidence includes the five v2 job steps for later offline use.
    Separately obtain the exact ZIPs and freeze independent anchors; this output does not prove execution.
    Requires --expect-attempt 1; missing, extra, expired or mismatched entries fail. No downloads.
    JSON contains check_runs and artifacts; does not replace the offline checkout bundle.
    Reads public Cairn CI metadata only; never proves the checkout or authorizes a merge.
  cairn task pr-checkout-inspect --pr <n> --run <n> --attempt <n> --expect-base <sha1> --expect-head <sha1> --expect-integration <sha1> [--json]
    Offline fxbin/cairn main only. Supply independent full lowercase SHA-1 anchors.
    Stdin: one JSON object (256 KiB max), schema="cairn-pr-checkout-bundle-v2", jobs[4], artifacts[4].
    Job: id, run_id, run_attempt, head_sha, name, status, conclusion, check_run_id, steps.
    Step: number, name, status, conclusion. Artifact: id, name, digest, zip_base64 (16 KiB decoded).
    Untrusted consistency only. Never authenticates checkout, approves or authorizes a merge.
    Combined mode adds --expect-workflow <id> and --reviewed-workflow-sha256 <sha256:...> (both required).
    Supply the approved SHA-256 independently, not from the evidence. Stdin then uses one JSON object
    (2 MiB max), schema="cairn-pr-checkout-source-v1", with checkout (the v2 object above),
    check_runs (the JSON object from pr-ci-observe --check-runs --json, 16 KiB max),
    and workflow_proof (commit_base64, root_tree_base64, github_tree_base64, workflows_tree_base64,
    workflow_blob_base64; raw Git object bodies, padding required, 64 KiB for commit and 256 KiB each for others).
    --require-catalog: combined mode with attempt 1 only; schema="cairn-pr-checkout-source-catalog-v1".
    Replace top-level check_runs with catalog (saved check_runs and artifacts, 32 KiB max); keep checkout
    and workflow_proof. The four ZIPs must match catalog IDs, names, lengths and digests.
    Direct alternative schema="cairn-pr-checkout-source-capture-v1": capture (unmodified
    --checkout-evidence JSON, 32 KiB max), archives (four id and zip_base64 pairs, 128 KiB
    total JSON and 16 KiB per decoded ZIP), workflow_proof (same as above). No paths, URLs or copied names/digests.
    All inputs are offline; does not authenticate their origin or prove what GitHub selected or executed.
  cairn task pr-snapshot-check <task-id> --head <full-sha1> --expect-seq <n> [scope flags] [--json]
    Stdin: one offline Anchor/Pull/Run JSON object (64 KiB max). No remote action or approval.
    Strict mode adds all flags below with independently obtained values, not copied from the snapshot:
      --issue-repository fxbin/cairn --issue-repository-id 1339594836 --issue <n> --issue-id <id>
      --issue-revision <sha256:hex> --expect-pull <n> --expect-workflow <id> --expect-run <id>
      --expect-attempt <n> --expect-integration <full-sha1>
    Optional in strict mode: --expect-task-digest <sha256:hex> pins task_digest retained independently
    from Issue-bound delivery-check --json. Not binding_digest or proof of the GitHub link.
  cairn task progress <task-id> --revision <n> [--summary <text>] [--remaining <item> ...] [scope flags] [--json]
  cairn task run <task-id> --revision <n> --assignment <id> --session <id> [--previous-run <run-id>] [scope flags] [--json]
  cairn task automate <task-id> --revision <n> [--rework-attempts <n>] [scope flags] [--json]
  cairn task continue <task-id> [--goal-handoff <file> --sequence-digest <digest> --workspace <path> --state-dir <path>] [scope flags] [--json]
    With a goal handoff, continue only the already-started current task; never start it for the first time.
  cairn task pause|resume|cancel <task-id> --revision <n> [scope flags] [--json]
  cairn task complete <task-id> --revision <n> --run <run-id> [--goal-handoff <file> --sequence-digest <digest> --workspace <path> --state-dir <path>] [scope flags] [--json]
  cairn workflow project-verify <local-create|local-plan|local-save-plan|preview|run|review|status> --stdin  # explicit version 1 typed JSON; no configuration or credential loading
    Requires a preprovisioned canonical private state directory layout; see the subcommand usage.
  cairn workflow isolated-rehearse --retain --candidate [--json]
  cairn workflow isolated-candidate-status <launch-id>
  cairn workflow builder-preview <proposal.json> --intent <text> [scope flags] [--json]
  cairn workflow builder-agent-series-preview <series-id> <draft-id> --revision <n> --preset <name> --first-at <RFC3339> --interval <duration> --window <duration> --count <n>
  cairn workflow builder-agent-series-run <series-id> <draft-id> --revision <n> --preset <name> --first-at <RFC3339> --interval <duration> --window <duration> --count <n> --confirm-digest <sha256:...>
  cairn workflow memory-preview <workflow-id> --step <id> [--ttl <duration>] [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow memory-capture <workflow-id> --step <id> [--ttl <duration>] --confirm-digest <sha256:...> [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-agent-series-status <series-id> [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-agent-template dual-review --intent <text> [scope flags] --json
  cairn workflow builder-agent-template case-assignment --roles <file> --intent <text> --workspace <path> --state-dir <path> [--config <path>] --json
    Offline template: two independent reviews, then synthesis and a human gate. Does not save, schedule or run.
  cairn workflow builder-agent-role-inspect <draft-id> --revision <n> --draft-digest <sha256:...> --role <role-a|role-b> --workspace <path> --state-dir <path> [--json]
    Read one frozen case role and static limits; no configuration or runtime access (does not take --config).
  cairn workflow builder-agent-draft-preview --preset <name> --intent <text> [scope flags] [--json]
  cairn workflow builder-agent-draft-generate --preset <name> --intent <text> --confirm-digest <sha256:...> [scope flags] --json
  cairn workflow builder-agent-preview <draft-id> --revision <n> --preset <name> --launch-id <id> [scope flags] [--json]
  cairn workflow builder-agent-root-pair <draft-id> --fixtures <file> --revision <n> --draft-digest <sha256:...> --launch-id <id> [--confirm-digest <sha256:...>] [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-agent-root-pair <launch-id> --status [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-agent-root-pair <launch-id> --join-preview --fixtures <file> [--show-output] [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-agent-join-target-preview <target-draft-id> <bindings.json> --launch-id <id> --fixtures <file> --revision <n> --draft-digest <sha256:...> --target-node <id> --workspace <path> --state-dir <path> [--json]
    Inspect provenance for one empty normalize_text root. No import, execution or confirmation digest.
  cairn workflow builder-agent-status <launch-id> [--ready-wave] [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-data-bindings <draft-id> <root-inputs.json> --revision <n> --draft-digest <sha256:...> --workspace <path> --state-dir <path> [--config <path>] --json
    root-inputs uses {"inputs":[{"node_id":"root","text":"..."}]}; outputs bindings only, not a review or run (8 KiB file limit).
  cairn workflow builder-data-preview <draft-id> <bindings.json> --revision <n> --draft-digest <sha256:...> [--max-parallel <1–6>] [scope flags] [--json]
  cairn workflow builder-data-run <draft-id> <bindings.json> --revision <n> --draft-digest <sha256:...> --confirm-digest <sha256:...> [--max-parallel <1–6>] [--record-receipt] [--require-review-ready] [scope flags] [--json]
  cairn workflow builder-data-receipt <sha256:...> [--explain-node <id> | --blocked-by <id> | --review-blockers] [--require-review-ready] [scope flags] [--json]
  cairn workflow builder-agent-cancel-pending <launch-id> --seq <n> --reason <text> [--workspace <path>] [--state-dir <path>] [--json]
  cairn workflow builder-agent-start <draft-id> --revision <n> --preset <name> --launch-id <id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow builder-save <draft-id> <proposal.json> --intent <text> --expected-revision <n> --confirm-digest <sha256:...> [--from-agent-candidate] [scope flags] [--json]
    --from-agent-candidate reads the unchanged template or model candidate JSON line; confirm its review.digest separately.
  cairn workflow builder-get <draft-id> [--revision <n>] [scope flags] [--json]
  cairn workflow builder-schedule-preview <draft-id> --revision <n> --draft-digest <sha256:...> --first-at <RFC3339> --interval <duration> --window <duration> --count <n> [scope flags] [--json]
  cairn workflow builder-schedule-simulate <draft-id> [same preview flags] --preview-digest <sha256:...> --observe-at <RFC3339> [scope flags] [--json]
  cairn workflow builder-schedule-dry-run <draft-id> [same simulation flags] --fixture <mock-results.json> [scope flags] [--json]
  cairn workflow status <workflow-id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn workflow run <task> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn workflow resume <workflow-id> [--seq <n>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn workflow accept <workflow-id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  cairn workflow definitions|history [scope flags] [--json]
  cairn workflow evidence <instance|data-receipt|model-attempt> <id> [--expected-seq <n>] [scope flags] [--json]
  cairn workflow builder-artifact-save <attempt-id> <exact-output-file> [scope flags] [--json]
  cairn workflow builder-artifact-input-preview <draft-id> <bindings.json> --revision <n> --draft-digest <sha256> --target-node <id> (--artifact-digest <sha256> [--source-field <field>] | --from-workflow <id> --from-node <id> --from-attempt <n> --from-ref <sha256>) [scope flags] [--json]
  cairn workflow builder-artifact-input-run <draft-id> <bindings.json> --revision <n> --draft-digest <sha256> --target-node <id> (--artifact-digest <sha256> [--source-field <field>] | --from-workflow <id> --from-node <id> --from-attempt <n> --from-ref <sha256>) --confirm-digest <sha256> [scope flags] [--json]
  cairn workflow artifact-ref <instance|data-receipt|model-attempt> <id> <node-id> [--attempt <n>] [--expected-ref <sha256>] [scope flags] [--json]
  cairn workflow save-definition <draft.json> [--expected-revision <n>] [scope flags] [--json]
  cairn workflow schedule-register <schedule-id> <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --config-fingerprint <sha256:...> --first-at <RFC3339> --interval <duration> [--miss skip|run_once|fail] [scope flags] [--json]
  cairn workflow schedule-registration <schedule-id> [scope flags] [--json]
  cairn workflow schedule-check <schedule-id> [scope flags] [--json]
  cairn workflow schedule-tail-opt-in-preview <schedule-id> --expires-at <RFC3339> [scope flags] [--json]
  cairn workflow schedule-tail-opt-in-confirm <schedule-id> --expires-at <RFC3339> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-tail-opt-in-status <schedule-id> [scope flags] [--json]
  cairn workflow schedule-tail-opt-in-revoke <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-authorization-preview <schedule-id> --expires-at <RFC3339> [scope flags] [--json]
  cairn workflow schedule-authorize <schedule-id> --expires-at <RFC3339> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-authorization <schedule-id> [scope flags] [--json]
  cairn workflow schedule-continuation-preview <schedule-id> --expires-at <RFC3339> [scope flags] [--json]
  cairn workflow schedule-continuation-confirm <schedule-id> --expires-at <RFC3339> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-continuation-status <schedule-id> [scope flags] [--json]
  cairn workflow schedule-continuation-revoke <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-continuation-run <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-await <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-await-with-tail <schedule-id> --confirm-digest <sha256:...> --tail-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-host-preview <manifest.json> [scope flags] [--json]
  cairn workflow schedule-host-run <manifest.json> --plan-digest <sha256:...> [scope flags] [--json]
    Host manifest: {"entries":[{"schedule_id":"id","start_digest":"sha256:...","tail_digest":"sha256:..."}]}
  cairn workflow recurring-preview <series-id> <recipe-task> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --first-at <RFC3339> --interval <duration> --window <duration> --count <n> [--sequential] [--max-model-requests-per-slot <n>] [scope flags] [--json]
  cairn workflow recurring-confirm <series-id> <recipe-task> [same preview flags] --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow recurring-cycle-export <series-id> --slot <n> [--slot <n> ...] --workspace <path> --state-dir <path> [--config <path>] [--expect-digest <sha256:...>]
  cairn workflow recurring-next <series-id> --workspace <path> --state-dir <path> [--config <path>] [--for-continue] [--json]
  cairn workflow recurring-status <series-id> [--results] [scope flags] [--json]
  cairn workflow recurring-revoke <series-id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow recurring-slot-prepare <series-id> --index <n> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow recurring-slot-status <series-id> --index <n> [scope flags] [--json]
  cairn workflow recurring-run <series-id> --confirm-digest <sha256:...> [--first-only] [scope flags] [--json]
    --first-only runs slot 1 of a sequential series and returns; later slots require explicit continuation.
  cairn workflow recurring-continue <series-id> --confirm-digest <sha256:...> --slot <n> [scope flags] [--json]
    Run one future sequential slot after explicit acceptance of every preceding slot.
  cairn workflow schedule-wake-status <schedule-id> [scope flags] [--json]
  cairn workflow schedule-watch <schedule-id> --workspace <path> --state-dir <path> --timeout <duration> [--config <path>] [--json]
  cairn workflow schedule-dispatch-status <schedule-id> [scope flags] [--json]
  cairn workflow schedule-revoke <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  cairn workflow schedule-preview --at <RFC3339> --due <RFC3339> --interval <duration> [--miss skip|run_once|fail] [--paused] [--assume-runtime] [--assume-owner] [--json]
  cairn workflow start <definition-id> --revision <n> [scope flags] [--json]
  cairn workflow pause|continue|cancel <workflow-id> --seq <n> --reason <text> [scope flags] [--json]
  cairn workflow approve|reject <workflow-id> <step-id> --seq <n> --reason <text> [--run <id> --operation <id> --fingerprint <digest>] [scope flags] [--json]
  cairn workflow retry <workflow-id> <step-id> --seq <n> --reason <text> [scope flags] [--json]
  cairn workflow reconcile <workflow-id> <step-id> --seq <n> --reason <text> --run <id> --operation <id> --verdict <value> [--evidence <ref>] [scope flags] [--json]

  cairn provider models [--query <name>] [--provider <id>] [--tool-call] [--reasoning] [--refresh] [--catalog-url <url>] [--catalog-cache <path>] [--limit <n>] [--json]
  cairn provider probe [--workspace <path>] [--config <path>] [--state-dir <path>] [--probe-tools] [--json]
  cairn provider configure --base-url <url> --model <name> --api-key-env <name> [--admission optional|required] [--save-preset <name>] [--overwrite-preset] [--user] [--overwrite] [--catalog-url <url>] [--catalog-cache <path>] [--workspace <path>] [--json]
  cairn provider admit --evidence <sha256> --decision admitted|rejected --reason <text> [--supersedes <sha256>] [--workspace <path>] [--config <path>] [--state-dir <path>]
  cairn provider status [--workspace <path>] [--config <path>] [--state-dir <path>] [--json]
  cairn init [--base-url <url>] [--model <name>] [--api-key-env <name>] [--catalog-url <url>] [--workspace <path>]
  cairn tui [--workspace <path>] [--local] [--admission optional|required] [--catalog-url <url>] [--catalog-cache <path>]

Scope flags:
  --workspace <path> --state-dir <path> --config <path>

Exit status:
  0 completed   2 usage/config   3 policy denied   4 failed
  5 cancelled   6 approval required   7 reconciliation required   8 state corrupt
`)
}

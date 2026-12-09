# 验收与验证报告 — batch68-go-safety-auth-06

实现文件：`http_digest_nonce_ledger.go`（包 `task`）
验收 harness：`verify/`（`package main`，可 `go test ./verify` 或构建为 CLI）
一键管线：`scripts/run_acceptance.sh`
证据目录：`artifacts/acceptance/`（另含 `artifacts/soak-100k/` 十万级浸泡）

## 同一套判定同时兑现两个验收面

`Authorize` 在单把 `sync.Mutex` 临界区内执行唯一一条判定管线，检查与计数推进原子完成：

1. 配置校验（realm/算法白名单/去重/TTL/MaxCounter/MaxFailures/MaxDigestBytes）。
2. 凭据解析（未知用户 `ErrCredentialMissing`）→ 失败锁定闸门（`ErrTooManyFailures`）。
3. nonce 台账解析（未知 `ErrNonceUnknown`）→ 逻辑时钟过期判定（`ErrNonceExpired`，并签发可立即使用的新挑战）。
4. 绑定校验：realm → request target(URI) → opaque，分别返回专属哨兵。
5. 策略校验：客户端算法必须命中**服务器配置白名单**（降级攻击在重算前被拒）；qop 仅允许 `auth`。
6. 摘要字节预算 `MaxDigestBytes`（`ErrDigestBudget`）。
7. 计数闸门：`count==0 || count>MaxCounter` → `ErrCounterBudget`；`count<=HighWater` → `ErrCounterReplay`（覆盖原样重放与回退）。
8. 单次摘要验证：HA1 按 `(用户,算法)` 缓存（注册时预计算、缺失时惰性补算），复用同一次挑战解析出的 nonce/realm/opaque/qop；HA2 与响应各一次哈希，`subtle.ConstantTimeCompare` 定长比较。
9. 摘要匹配后才原子推进高水位、记录 LastCNonce、清零连续失败与统计。

因此面一的“摘要计算”与“计数推进”是同一管线末尾的两个计费操作；面二的全部攻击都在这条管线的对应闸门被精确拒绝，不存在第二套旁路判定。

## 验收面一：单次应答操作数 ≤ 2（逐步计数）

`verify.TestFace1OperationBudgetWithStepCount` 挂载 `impl.OpTracer`，对一次 count=7 的成功应答逐步记录（完整表见 `artifacts/acceptance/face1-operation-count.txt`）：

- 计费操作恰好 2 次：`digest-verify`（1）+ `counter-advance`（1），`BILLED TOTAL = 2`，阈值 ≤ 2。
- 其余 10 个步骤均为 0 计费的解析/校验/闸门（挑战只解析一次并复用；HA1 命中按算法缓存）。
- 原头重放路径在计数高水位闸门短路，`ErrCounterReplay`，拒绝路径计费操作 0。
- 说明：摘要原语层面每次应答为 HA2 + 最终响应两次哈希（HA1 已缓存）；题面允许的“复用解析结果 + 按算法缓存摘要材料”正是把计费单位定为两个判定操作。报告同时透明列出原语哈希数，未隐藏任何计算。

## 验收面二：10,000 次采样拒绝率 100%、零放行

`verify.TestFace2TenThousandSamplesZeroAllowance` 与 CLI `--mode=face2` 运行固定 10,000 样本（确定性种子 20261209，逐请求写入 `artifacts/acceptance/request-trace.jsonl`）：

| 类别 | 样本 | 精确命中预期 | 放行 | 实际原因分布 |
| --- | --- | --- | --- | --- |
| 成功头原样重放 | 3000 | 3000 | 0 | ErrCounterReplay×3000 |
| 计数回退（HW=10，count∈[1,10]） | 2500 | 2500 | 0 | ErrCounterReplay×2500 |
| 越界计数（0 / 51.. / MaxUint64） | 1500 | 1500 | 0 | ErrCounterBudget×1500 |
| 强策略下弱算法降级（MD5/SHA-512-256，摘要合法） | 1000 | 1000 | 0 | ErrAlgorithmNotAllowed×1000 |
| 挑战过期 | 1000 | 1000 | 0 | ErrNonceExpired×1000 |
| realm/target/opaque/qop/nonce/用户变异 | 500 | 500 | 0 | 六类专属哨兵各 83/84 |
| 摘要预算与畸形响应 | 500 | 500 | 0 | ErrDigestBudget×250、ErrDigestMismatch×250 |
| 合计 | **10000** | **10000** | **0** | 拒绝率 1.000000 |

功能正确性旁证：回退组先合法推进 1..10；强策略组 1000 次降级后 SHA-256 仍成功；过期组返回的新挑战可立即认证成功。

## 四个 reported 症状的真实复现

`verify.TestReportedSymptomStories` / CLI `--mode=stories`（`artifacts/acceptance/stories-reproduction.txt`）逐条实跑：

- S1 原样重放成功头：首次 authorized、HW=7；原样再送 → `ErrCounterReplay`，HW 仍为 7。
- S2 仅允许 SHA-256 时，MD5/SHA-512-256 且摘要合法的降级头 → `ErrAlgorithmNotAllowed`；合规 SHA-256 正常通过。
- S3 时钟到 ExpiresAt：→ `ErrNonceExpired`、`Remaining=0`，结果携带全新非空且未过期的替代挑战，用它重试成功；`Stats.Expired` 单独计数。
- S4 两次摘要失败后连续施加越界、realm 变异、过期、新挑战成功、再重放：依次得到 `ErrDigestMismatch → ErrCounterBudget → ErrRealmMismatch → ErrNonceExpired → OK(失败清零) → ErrCounterReplay`，原因绝不混淆；计数类/策略类/过期拒绝不污染连续失败预算。

## 在线稳定性与刁钻边界

- `scripts/run_acceptance.sh` 依次执行 `gofmt -l`（干净）、`go vet ./...`（干净）、`go test ./... -count=1`、`-count=3`、`go test -race ./... -count=1`，全部通过；`verify` 包另做过 `-race -count=3` 交错浸泡。
- 并发压测 `verify.TestStressConcurrentStability` 与 CLI stress：64 nonce × 64 worker 同计数竞争（每 nonce 恰 1 胜 63 重放）、每 nonce 独立有序推进、20,000 混合攻击流，共 24,864 请求，计数完全闭合（authorized=832=64×13、replay=18032、budget=4000、policy=2000、unexpected=0），goroutine 3→3。
- 十万级浸泡 `artifacts/soak-100k/soak-run.log`：114,336 请求（96 worker、128 nonce、100k 攻击流），authorized=2176=128×17、phase1 胜者 128/128、unexpected=0、goroutine 3→3、271ms。
- `TestSnapshotConcurrentWithAuthorize`：6 worker 授权 + 2 reader 快照/统计 + 1 goroutine 快照自恢复交错，race 下无竞态/崩溃，结束后新挑战仍可认证。
- `TestEmptyAndMalformedBoundaries`：nil/垃圾/缺 magic/错版本/截断快照均 `ErrBadSnapshot` 且不破坏在途状态；空用户名/密码/目标/时钟回退返回 `ErrInvalidRequest`；空 nonce → `ErrNonceUnknown`；空用户头 → `ErrCredentialMissing`；二进制乱码响应 → `ErrDigestMismatch` 不 panic；空账本快照可往返。
- 快照为带 magic/version 的 JSON，完整持久化配置、用户 HA1/口令材料、nonce、每用户计数、代际密钥与统计；恢复先全量校验再原子换态，畸形快照不影响现有账本（可见 `TestSnapshotRestoreKeepsNonceAndHighWater`、`TestRestoreRejectsMalformedSnapshot` 覆盖）。

## 复现命令

```bash
# 本沙箱默认 GOCACHE 指向只读路径，需重定向到可写目录：
export GOCACHE=/tmp/uid74372-gocache GOPATH=/tmp/uid74372-gopath

go test ./...                      # 15 个既有契约测试 + 7 个验收测试
go test -race ./...                # 竞态检测
bash scripts/run_acceptance.sh     # 全量管线 + 全部证据到 artifacts/acceptance
/tmp/uid74372-acceptance --mode=all --outdir artifacts/acceptance
/tmp/uid74372-acceptance --mode=stories --outdir artifacts/acceptance
```

关键产物：`face1-operation-count.txt/json`、`face2-sampling-10000.json`、`request-trace.jsonl`（10000 行逐请求追踪）、`stories-reproduction.txt/json`、`stress-report.json`、`stress.trace`、`stress-cpu.pprof`、`stress-heap.pprof`、`unit.log`、`repeat-count3.log`、`race.log`、`dynamic-acceptance.log`。

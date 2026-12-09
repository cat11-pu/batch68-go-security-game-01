# batch68-go-safety-auth-08

模块路径：`gsb/batch68-go-safety-auth-08`
包名：`task`
实现文件：`webauthn_backup_eligibility_ledger.go`
用例目录：`tests/`

## 题面

验收面一签名计数器严格单调：同一凭据在同一代际内计数器必须严格递增，回落、持平或单次前跳超过 64 都判为克隆证据并立即拒绝；累计两次可疑证据后该凭据必须被隔离，后续断言一律拒绝。验收面二备份资格一致性：备份资格与备份状态只能按合法迁移推进，不合格凭据被标记已备份、旧代际同步、重复同步随机数、跨设备同步缺少用户验证前置等情形，在 5000 次并发断言与同步混合压测中拒绝率必须为 100%，且每次拒绝后计数器、代际和状态快照不得被污染。允许的权衡是同一凭据在同步成功后复用代际校验结果，但不得以任一面未达标换取另一面；两面必须在同一批压测中同时满足，并通过真实并发压测、采样与追踪复现。在线稳定性要求长时间并发下无死锁、无数据竞争、无计数漂移；刁钻边界包括空标识、重复设备、计数器跳变、代际上限、隔离后恢复以及快照损坏；必须借助终端工具链反复构建、测试与采样，只读源码无法定论。

可观测异常现象：同一凭据在并发断言下偶尔接受了两个相同计数器，克隆记录数量与拒绝数对不上；备份状态同步成功后旧代际的断言仍被接受，重复随机数还能再次推进代际，或者隔离凭据仍能取得用户验证凭据；快照恢复失败后原有计数器被清零、状态被部分覆盖。

## 运行方式

```bash
go test ./...
```

额外边界用例：`tests/zz_uid74374_boundary_test.go`（空标识、零值回退、字节级快照损坏原子性、隔离/吊销随快照恢复、代际上限不消耗 nonce）。

## 实现与验收结构

- `webauthn_backup_eligibility_ledger.go`：`WebauthnBackupEligibilityLedger` 的完整实现。所有公开方法在同一把 `sync.Mutex` 临界区内执行“校验 → 判定 → 提交”，整条管线可线性化，天然消除并发下“两个相同计数器同时被接受”与数据竞争。
- 验收面一（计数器/克隆）：首个计数器观测建立基线（允许任意首跳，覆盖从 0 直接起跳）；此后同一代际内必须严格递增；`observed <= stored` 记 `ErrCounterRegression`，`observed-stored > MaxCounterJump` 记 `ErrCounterJump`，二者各写一条 `CloneEvent` 并累加 `Strikes`；`Strikes >= CloneStrikeLimit` 立即隔离（累计计数 `Quarantined` 只增一次），后续断言/颁发 UV/同步/续期一律 `ErrCredentialQuarantined`；`observed > MaxCounterValue` 返回 `ErrCounterCeiling` 但不计克隆证据。计数器为 0 且基线仍为 0 的零值只读观测按“计数器不支持”容忍；一旦出现过正计数器，再提交 0 即回退证据。
- 验收面二（备份资格/状态机）：设备必须存在且属于同一用户；不合格凭据固定 `NotBackedUp` 且钉在登记设备，任何同步/跨设备断言都被拒；合格凭据仅在 `NotBackedUp ↔ BackedUp` 真实迁移时代际加一，同态新 nonce 为接受的 no-op（不推进代际）；同步以 `ExpectedGeneration` 做乐观并发校验，旧/未来代际一律 `ErrGenerationStale`；nonce 全局一次性、容量上限硬约束，重复 nonce 返回 `ErrDuplicateSync`，被拒同步不记录 nonce、不增设备同步数；代际迁移越过 `MaxGenerations` 返回 `ErrGenerationLimit` 且不产生任何副作用。
- UV 凭据为单次使用：仅在断言全部闸门通过后才删除 grant；计数器/状态/代际等拒绝路径保留 grant 以便同一凭据重试（与公开用例的复用语义一致）。吊销与续期会清除该凭据的 outstanding grants；续期进入下一代并重置计数器与备份状态。
- 快照：JSON  envelope 携带格式版本、配置、设备、凭据（含 `counterArmed` 基线标记）、grants、克隆事件、nonce、grant 序列与累计计数；`Restore` 先完整解码并做严格一致性校验，全部通过后才整体替换状态，任何坏快照（nil/乱码/截断/`{}`/非法字节/篡改）都返回包装的 `ErrBadSnapshot` 且现场状态零改动。
- `verify/`：真实并发验收 harness（`package main`，可 `go run ./verify` 或 `go test ./verify`）。`RunCampaign` 在同一账本、同一批运行中混合 32 条带本地预言机的车道 worker、32 线程消费的精确 5000 例攻击矩阵（5 类各 1000）、计数器/同步/nonce 线性化波次、采样器（周期 `Stats`+`Snapshot`+goroutine 数）以及快照混沌与隔离恢复阶段；`RunSoak` 执行 64×2000=128,000 次带逐 worker 预言机对账的长浸泡。
- `scripts/run_acceptance.sh`：一键管线（gofmt、vet、单测、`-count=20` 与 shuffle、`-race ./...`、`GOMAXPROCS=1 -race -count=50` 焦点并发、构建 CLI、联合战役、12.8 万浸泡、race 浸泡、从 JSONL/JSON 文件独立对账、生成 Go execution trace），证据写入 `artifacts/ledger-acceptance/`。

## 复现实验

```bash
go test ./... -count=1
go test -race ./... -count=1
bash scripts/run_acceptance.sh
# 单独运行动态验收 CLI
go run ./verify --mode=all --outdir artifacts/ledger-acceptance --seed=20261209
# 从落盘追踪独立对账
go run ./verify --mode=reconcile \
  --trace artifacts/ledger-acceptance/mixed-trace.jsonl \
  --report artifacts/ledger-acceptance/campaign-report.json
```

最近一次管线结果见 `artifacts/ledger-acceptance/LEDGER-ACCEPTANCE-SUMMARY.md` 与各 `.log`/`.json`/`.jsonl` 证据。

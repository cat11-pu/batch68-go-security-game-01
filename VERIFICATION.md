# VERIFICATION — batch68-go-safety-sys-10

任务：`batch68-go-safety-sys-10`（`gsb/batch68-go-safety-sys-10`，Go 1.23，纯标准库）。
目标：在同一个 `ProtectedHardlinkGate` 实现里同时达标两个验收面，并修复题面列出的全部缺陷症状；所有结论均由真实 `go test`、采样 oracle、并发压测、race、pprof/trace 与变异测试复现得到，而非静态推断。

环境：`go1.23.4 linux/amd64`，16 CPU，WSL2（`Linux ... 6.18 ... microsoft-standard-WSL2`）。
复现入口：仓库根目录执行 `go test ./...`（README 指定命令）；完整证据流水线执行 `bash scripts/run_acceptance.sh`；变异自检执行 `bash scripts/mutation_check.sh`。

## 1. 两个验收面与实现的映射

### 验收面一：判定开销与代际失效

- 全部门禁状态由一把 `sync.Mutex`（即“索引节点锁”）串行化；`Link` 的“解析 → 预检 → 一次属性快照 → 一次权限判定 → 代际栅栏 → 原子提交”整段都在同一把锁内（`protected_hardlink_gate.go:401`）。
- 每次 `Link` 只构造**一个** `linkSnapshot`（`protected_hardlink_gate.go:450`，一次性读取目标 owner/mode/generation 与目录 owner/mode），并只调用**一次** `adjudicateLink`（`protected_hardlink_gate.go:282`）；meter 对每次 Link 计 `Snapshots++/Judgements++`，trace 逐条记录 `Snapshots/Judgements/DecisionSteps`，上限 2048 条环形保留。
- 目标保护链严格 3 步（`judgeTargetProtection`，`protected_hardlink_gate.go:266`）：
  1. 特权：`UID==0` 或 `Caps&CapFowner != 0` → 1 步放行；
  2. `caller.UID == inode.Owner` → 2 步放行（owner 用 `(mode>>6)&0o7`）；
  3. 非属主按 other 位 `mode&0o7` 必须同时含读位 `0o4` 与写位 `0o2` → 3 步；缺任一位即 `ErrPermissionDenied`。
  目录写权限单独裁决（`classHasWrite`，目录 owner 用 owner 三元组，否则 other 写位 `0o002`，特权绕过）；粘滞位只作用于 `Remove/Rename`（`stickyAllows`，`protected_hardlink_gate.go:296`：特权 / 目录 owner / 被删目标 inode owner），**不**参与 Link。
- 代际栅栏在判定后、提交前比对 `inodeRec.info.Generation == snapshot.targetGen`，不一致则计 `StaleFences` 并整体返回 `ErrStaleJudgement`（`protected_hardlink_gate.go:471`）。`SetMode/SetOwner`（`protected_hardlink_gate.go:634` 等）在同一把锁内改属性并 `Generation++`；非法 mode（`>0o7777`）直接 `ErrInvalidRequest` 且不推进代际。由于快照与提交同锁，并发代际轮转无法在一次 Link 的判定窗口内插入；代际风暴压测 `staleFences=0` 反向证明该纪律（见 §3）。
- 开销被测试硬性校验：根包 `TestLinkFaceOneMeterBudget`（`hardlink_gate_spec_test.go:92`）断言 4 次 Link 账单恰为 4 快照/4 判定、每条 trace `Snapshots<=1 && Judgements<=1 && DecisionSteps<=3`；verify 包 `TestFace1SnapshotStepBudget` 跑 5 个场景并对全部历史 trace 查重。

### 验收面二：计数不变式与精确天花板

- `Link` 的所有拒绝分支都在任何状态变更之前返回：空名 → `ErrInvalidRequest`；未知目录 → `ErrDirNotFound`；未知 inode → `ErrInodeNotFound`；目标非文件 → `ErrIsDirectory`；跨文件系统 → `ErrCrossDevice`；重名 → `ErrNameExists`；`MaxLinksPerFile>0 && Links>=Max` → `ErrLinkLimit`；`MaxEntriesPerDir>0 && len(entries)>=Max` → `ErrDirBudget`；权限/代际失败同理。拒绝路径只递增观测计数器（`Stats.Rejections`、meter），不触碰条目表、`order` 与 `inode.Links`。
- 成功路径的提交是锁内不可失败的一组 map/slice/counter 推进（`protected_hardlink_gate.go:480` 起）：`entries[name]=target`、`order=append`、`inode.Links++`、`Stats.Entries++`、`Stats.Links++`、`LinkSuccess++`。计数**只在**目录项落表的同一临界区里加 1，不存在“先加计数再建项、建项失败留错账”的路径，也没有半创建目录项。
- 初始 `CreateInode` 置 `Links=1`（基线）且不建目录项；每次成功 Link 恰好 +1 并新增一条引用；`Remove` 删条目并 `Links--`；`Rename` 只移动名字、不改计数。因此不变式恒为 `inode.Links == 1 + 所有目录中引用该 inode 的条目数`。
- 该不变式有三重独立校验：
  1. 生产审计方法 `CheckInvariants()`（`protected_hardlink_gate.go:686`）：锁内校验 name/ID 索引、`entries` 与 `order` 集合完全一致、无重名/空名/悬空引用、逐 inode 链接数关系、`Stats` 三个 gauge 与记录一致；
  2. verify 压测结束后通过**导出 API** 全量扫描名字宇宙 + `Stat` 重建图（`externalConsistencyCheck`，`verify/harness.go:1115`）；
  3. Face2 万级随机样本每个样本后做不变式核对（`RunFace2`，`verify/harness.go:623`）。
- `Restore` 现在也按恢复出的条目图重算并校验每个 inode 的 `Links`（`protected_hardlink_gate.go:983` 附近），结构/计数不一致的快照一律 `ErrBadSnapshot` 且不替换活状态；解码在新 state 上完整校验后才原子 swap。

### 题面六个症状 → 修复点 → 覆盖测试

| 题面症状 | 修复语义 | 主要覆盖 |
| --- | --- | --- |
| 非属主对只读目标建链被放行 | 非属主必须 other 位同时有 r+w；`0o644/0o444/0o222/0o022/0o000/0o664/0o662` 全矩阵拒绝 | `tests/.../TestLinkDeniedWithoutTargetAccess`、根包 `TestProtectedLinkDecisionMatrix`、story `story-readwrite-required-*`、Face2 `permission_denied` 1096 样本 |
| 计数先加、目录项失败留错账 | 所有预检/裁决在前，提交在锁内最后一步原子完成 | `TestLinkLimitRejectsWithoutCounting`、`TestLinkRejectsUnknownNamesAndDuplicateEntries`、story S2 七类失败 `links/entries` 前后差值均 0 |
| 粘滞目录非属主删他人文件被允许 | 粘滞 Remove/Rename 三选一放行，否则 `ErrStickyDenied` 并计 `StickyDenials`；粘滞不影响 Link | `TestStickyDirectoryDeniesOtherUsers`、`TestStickyDirectoryAllowsOwnerAndDirOwner`、根包 `TestDirectoryWriteGateAndStickyRules`、story `story-sticky-deny` |
| 目录/跨 FS 先建项再报错、回滚不干净 | `Kind!=File` → `ErrIsDirectory`；`dir.FS!=inode.FS` → `ErrCrossDevice`，均在写表前拒绝 | story S2 `failure-cross-fs`、Face2 `cross_device` 4027 样本、变异 M4 被 `TestReportedSymptomStories/TestFace2SamplingInvariants` 捕获 |
| 仅读或仅写权限被放行 | 第 3 步要求 `r&w` 同时具备 | 决策矩阵 14 例（含 `0o664` 仅读、`0o662` 仅写、`0o200` 属主写但 other 空） |
| 并发/边界/泄漏风险 | 单锁原子化、race-clean、无后台 goroutine、快照恢复并发安全 | `go test -race ./...`、四个并发竞速场景、64 worker 混合压测、`TestConcurrentSnapshotRestore` |

## 2. 仓库新增/修改文件

- `protected_hardlink_gate.go`：完整实现（约 1006 行，gofmt-clean），保留原桩的全部导出类型/错误/方法签名；新增 meter/trace、`CheckInvariants`、快照计数图校验。
- `hardlink_gate_spec_test.go`：根包白盒测试 5 个（权限链矩阵、目录写/粘滞规则、Face1 账单预算、内部计数不变式、`CheckInvariants` 纠错能力）。
- `tests/test_protected_hardlink_gate_test.go`：权威公开 15 测试（未改动，全部通过）。
- `verify/`：终端动态验收工具与 Go 测试包装（`harness.go` 20 个故事 + Face1 + Face2 万样本 oracle + 边界 + 竞速 + 混合压测；`edges.go`；`main.go` CLI/pprof/trace；`acceptance_test.go` 7 个 `go test` 用例）。
- `scripts/run_acceptance.sh`：8 阶段流水线（gofmt、vet、单测 count=1、count=3、race count=1、并发套件 race count=3、构建 harness、全量动态运行并产出 profile/trace/JSON/JSONL）。
- `scripts/mutation_check.sh`：M1–M4 四类缺陷变异的一次性 /tmp 副本自检。
- `artifacts/acceptance/`：本次最终运行的全部证据日志与报告。

## 3. 真实运行、采样、压测与定位记录

### 3.1 标准测试闸门（最终代码）

- `gofmt -l .`：无输出；`go vet ./...`：无问题（`artifacts/acceptance/vet.log` 为空）。
- `go test ./... -count=1`：三个包全部 `ok`（`artifacts/acceptance/unit.log`）：root `0.002s`、`tests` `0.002s`、`verify` `0.175s`。
- `go test ./... -count=3`：全部 `ok`（`repeat-count3.log`，verify `0.504s`）。
- `go test -race ./... -count=1`：全部 `ok`（`race.log`）。
- `go test -race ./verify -run 'TestRaceScenarios|TestMixedConcurrentStress' -count=3`：`ok ... 1.548s`（`race-repeat.log`）。
- 追加 `go test -race ./... -count=3`：三包全部 `ok`（root `1.015s`、tests `1.015s`、verify `1.830s`）。
- 公开测试 verbose：`artifacts/acceptance/public-tests-verbose.log` 中 `--- PASS` 恰 15 个；根包 5 个、verify 7 个测试 verbose 见 `spec-tests-verbose.log`、`verify-tests-verbose.log`。
- 说明：会话中一次全量 race 重复曾因共享 `/tmp` tmpfs 被其他 UID 缓存占满（`no space left on device`，链接阶段失败）而中断；将 `GOTMPDIR` 指向工作区大盘目录后同一命令立即通过。这是机器共享存储问题，与代码无关；流水线内的 race 阶段在空间充足时已全部通过。

### 3.2 全量动态验收（`scripts/run_acceptance.sh`，seed=20261209）

`artifacts/acceptance/dynamic-acceptance.log` 与各 JSON：

- 缺陷故事：`stories pass=true checks=20`，20/20 `[PASS]`（日志中 `[PASS]` 合计 31 = 20 stories + 7 edges + 4 race，`[FAIL]` 0）。
- Face1（`face1.json`）：5 个场景账单均为 `snapshots=1 judgements=1`，步数 owner=2 / 只读非属主=3(拒) / CAP=1 / root=1 / 0666 非属主=3(放)；总计 `snapshots=5 judgements=5 maxSteps=3 violations=[] pass=true`。
- Face2（`face2.json`、`face2-samples.jsonl`，10000 条）：独立 oracle 逐样本裁决 `matched=10000 mismatches=0 allowances=0 invariantViolations=0 elapsed=16ms pass=true`。分类计数：`success 1141`、`permission_denied 1096`、`cross_device 4027`、`link_limit 1028`、`dir_budget 258`、`name_exists 492`、`invalid_request 523`、`dir_not_found 740`、`inode_not_found 695`。
- 边界（`edges.json`）7/7：非正阈值 64 连链后 `Links=65`；零/越界 ID 与空名全部精确哨兵；非法 mode `0o10000` 拒绝且 gen 保持 1；同名 rename 幂等且计数不变；快照往返 stats/ID/计数一致；5 类畸形快照全部 `ErrBadSnapshot` 且活状态不变；粘滞目录不阻止 Link。
- 竞速（`race.json`）：
  - 同名 64 并发：`winners=1 losers=63 unexpected=0`，条目与 `Links=2`；
  - `MaxLinksPerFile=5`、128 个不同名并发：`ok=4 want=4 limited=124`，最终 `Links=5`、恰好 4 个条目（基线 1 + 4）；
  - `MaxEntriesPerDir=3`、128 并发（各自新 inode）：`ok=3 budget=125`，`Stats.Entries=3`；
  - 32 worker 代际轮转（SetMode/SetOwner）+ Link 风暴 4000 次：`linkOK=1332 unexpected=0 staleFences=0`。
- 混合压测（`stress.json`，64 worker、总量 19968 次调用 = 312×64）：`linkOK=1665 linkReject=7282 removeOK=1525 renameOK=561 adminCalls=1983 unexpected=0 staleFences=0`；`invariantOk=true externalOk=true pass=true`；延迟 `p50=160ns p95=3750ns p99=1275253ns`；goroutine `3 -> 3`（无泄漏）。`mutex.prof` 经 `go tool pprof -top` 显示锁延迟样本为 0（`mutex-top.txt`：`Showing nodes accounting for 0, 0% of 0 total`）；`cpu.prof`/`trace.out` 显示热点集中在 runtime futex/分配与 JSON 输出，Gate 临界区自身无可见争用。

### 3.3 关键定位：压测“对账失败”是 harness 影子模型的乱序问题，不是 Gate 缺陷

- 现象：交接前的 5-seed  endurance 中，seed `20261512`（32 worker、8000 请求）在混合压测段偶发 `reconcile=false`；本会话用当时的仪器化二进制重跑 20 次，第 11 次复现，详情为 `modelled entry d=3 name="r13" inode=4 but gate points to 7`（另有一次为模型缺条目而 Gate 有条目）。
- 定位：harness 的 `entryModel` 在**每次 Gate 调用返回之后**才加自己的锁更新，模型更新顺序与 Gate 内 `mu` 线性化的提交顺序不保证一致。构造出的交错（Gate 提交序）为 `Rename(n05→r13, i4)` → `Remove(r13)` → `Rename(n09→r13, i7)`，Gate 终态正确为 `r13→i7`；而三个 worker 的模型更新以另一种顺序获得模型锁，乱序重放为 `Rename(n09→r13)` → `Remove(r13)` → `Rename(n05→r13)`，影子模型终态变成 `r13→i4`。Rename/Remove 这类非交换操作使事后影子模型不再是合法线性化历史；`-race` 全程干净也排除了 Gate 数据竞争。
- 修复（根因层面，而非放宽断言）：
  1. 生产代码新增权威审计 `CheckInvariants()`（锁内校验图/索引/计数/gauge），并在 `Restore` 中加入同一计数图校验；
  2. `RunStress` 的通过判据改为 `Unexpected==0 && CheckInvariants()==nil && 导出 API 全扫描一致 && StaleFences==0`（`verify/harness.go:1097`、`verify/harness.go:1103`）；旧影子模型对账保留为 `reconcileOk/reconcileDetail` 信息项，不再决定 `Pass`；
  3. 根包新增 `TestCheckInvariantsAuditsCountGraph`，人为把 `Links+5`、`stats.Entries+1` 后断言审计必报错，证明审计不是空转。
- 修复后验证：同一 seed/配置连跑 **30/30 通过**（`pass/invariant/external` 全 True）；影子模型仍有 2 次错位（`r18 inode=4 but gate points to 5`、`r13 gateInode=5 model=0 modelled=false`），但权威两项全部为 True——与诊断完全吻合。随后 31 组浸泡矩阵（seed `1,2,3,7,42,100,20261209,20261512,31337,99999` × worker `4/16/64` × 4000 请求，外加 64 worker/200000 次大压测）**31/31 通过、0 硬失败**，其中影子模型信息性错位 3 次，权威检查无一例外全绿。
- 极具说服力的是：最终 `run_acceptance.sh` 的规范种子 64-worker/20000 运行中，旧影子判据当场再次报错位（`stress.json`：`reconcileOk=false`，`... name="n33" gateInode=5 model=0 modelled=false`），而 `invariantOk=true externalOk=true`、`pass=true`、流水线退出 0。若沿用旧判据，这条标准验收流水线会被 harness 自身的假阳性随机判失败。

### 3.4 变异测试（`scripts/mutation_check.sh`，证据 `artifacts/acceptance/mutation-*.log`）

| 变异 | 注入内容 | 结果 | 捕获者（摘要） |
| --- | --- | --- | --- |
| M1 | `judgeTargetProtection` 末尾改为无条件 `return 3,true`（放松非属主 r+w） | CAUGHT | 根包 `TestProtectedLinkDecisionMatrix`/`TestLinkFaceOneMeterBudget`、公开 `TestLinkDeniedWithoutTargetAccess`、verify stories |
| M2 | 删除 Link 提交中的 `inodeRec.info.Links++` | CAUGHT | 公开 `TestOwnerLinkUpdatesLinkCount`/`TestLinkLimitRejectsWithoutCounting` 等、根包 `TestGateInternalCountInvariants` 与新 `TestCheckInvariantsAuditsCountGraph`、verify 压测不变式 |
| M3 | `stickyAllows` 开头 `return true`（粘滞旁路） | CAUGHT | 公开 `TestStickyDirectoryDeniesOtherUsers`、根包 `TestDirectoryWriteGateAndStickyRules`、verify stories |
| M4 | 删除 `dirRec.fs != inodeRec.info.FS` 跨 FS 拒绝 | CAUGHT | 公开测试与根包仍绿，但 verify `TestReportedSymptomStories` 与 `TestFace2SamplingInvariants` 失败（证明新增 harness 覆盖了清单盲区） |

变异得分 **4/4**（`mutation-summary.log`）。

## 4. 可复现命令

```bash
# 权威评分命令（README）
go test ./...

# 重复与竞态
go test ./... -count=3
go test -race ./... -count=1
go test -race ./... -count=3

# 一键完整证据流水线（格式化/vet/单测/race/10k 采样/竞速/64w 压测/profile/trace）
bash scripts/run_acceptance.sh
# 产物：artifacts/acceptance/{summary,face1,face2,face2-samples.jsonl,stories,edges,race,stress}.json
#       以及 unit/repeat-count3/race/race-repeat/vet/dynamic-acceptance 日志与 cpu/mem/mutex.prof、trace.out

# 变异自检
bash scripts/mutation_check.sh
```

若默认 `GOCACHE/GOTMPDIR` 所在目录不可写或空间不足（本中继沙箱需显式指定）：

```bash
export GOCACHE=/tmp/uid74410-gocache GOPATH=/tmp/uid74410-gopath GOTMPDIR=/tmp
# /tmp 被占满时把 GOTMPDIR 指到工作区大盘目录（如 <repo>/.gotmp，用完删除）
```

单独复现抖动定位（修复前的 harness 判据会偶发失败；修复后以下命令应始终 `pass=true` 且 `invariantOk/externalOk=true`）：

```bash
go build -o /tmp/uid74410-acceptance ./verify
for i in $(seq 1 30); do
  /tmp/uid74410-acceptance --mode=stress --seed=20261512 --workers=32 --requests=8000 \
    --outdir=/tmp/uid74410-rep$i
  cat /tmp/uid74410-rep$i/stress.json | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["pass"], d["invariantOk"], d["externalOk"], d["reconcileOk"])'
done
```

## 5. 结论

两个验收面在同一实现中同时成立且互相加强：锁内单次快照+单次判定+≤3 步链+代际栅栏保证面一；全部拒绝路径零变更、成功路径条目与 `Links` 同临界区恰好 +1、双阈值精确封顶且无半创建项，并有生产审计、导出 API 扫描、万样本 oracle、并发竞速与 20 万次浸泡共同保证面二。15 个公开测试与全部新增测试在普通/重复/race 下通过；20 个缺陷故事、10000 采样、4 个竞速场景、64 worker 混合压测与 4/4 变异得分均有落盘证据；压测 harness 自身的影子模型乱序假阳性已被真实复现、定位并以权威不变式审计根除。正常链接（属主、具备 r+w 的非属主、CAP_FOWNER、UID 0）在各目录/文件权限组合下均可用。

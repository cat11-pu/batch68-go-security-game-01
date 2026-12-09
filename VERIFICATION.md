# UID74377 验收与并发压测报告 — batch68-go-safety-auth-11

- 任务：`batch68-go-safety-auth-11`（TLS ECH 加密问候配置与重试配置一致性门，类型 `TLSECHRetryConfigGate`）
- 环境：`go version go1.23.4 linux/amd64`，`gcc` 可用（`-race`），内核 WSL2 Ubuntu，日期 2026-12-09（Asia/Shanghai）
- 结论：**两个验收面在同一实现上同时达标**。官方 15 个用例与新增 4 个顶层验收测试（边界矩阵含 6 个子用例，模块合计 19 个顶层测试）在普通模式、`-race`、`-count=20`、随机序重复下全部通过；独立 64 路压测/采样/追踪累计运行 22 万+ 次选中决策，错配 0、决策错误 0、超限拒绝率 100%；故意注入 5 类缺陷的变异副本被同一套工具链稳定捕获。

## 一、验收阈值与实测

| 验收面 | 阈值 | 实测（固定实现，多轮重复） | 结论 |
| --- | --- | --- | --- |
| 面一：公开名称与外层名称严格绑定 | 100%，错配数 0 | 独立 harness 各轮 `binding_violations=0`；代表性轮次 12,800/12,800 选中 `PublicName==OuterSNI==请求名`；重压 race 轮 32,000/32,000；后缀探针 `example.net` 512/512 正确拒绝、大写/尾点探针 512/512 正确拒绝；Go 压测内 64×60=3,840 次/轮全部一致并回溯 `ConfigList(gen)` 历史条目核对 Version/ConfigID | 达标 |
| 面二：64 路并发轮换+连续采样决策错误 0；超上限 100% 拒绝 | 错误数 0；超限拒绝 100% | 每轮 64 worker 混合“唯一生成代际轮换 + 稳定名采样”，`decision_errors=0`、`history_violations=0`；并发超限风暴 640/640（race 轮 360/360、重压 800/800）返回 `ErrConfigListLimit`，串行 100/100；拒绝后 `CurrentGeneration()` 不移动 | 达标 |
| 缓存权衡不牺牲阈值 | 轮换后缓存不得再生效 | 代际决策缓存键含 `(generation, outerSNI, offered 编码)`，每次成功 `InstallConfigList`/`Restore` 整体重置；白盒测试 `TestDecisionCacheScopedToGeneration` 断言命中不增长、轮换/恢复后 len=0 | 达标 |
| 在线稳定性 | 无崩溃/死锁/泄漏 | `go test -race ./... -count=5`、`-race -shuffle=74377 -count=3`、harness race 多轮（含 32k 重压）均无 `DATA RACE`；harness 结束 `NumGoroutine 1→1`；实现不启动任何后台 goroutine，所有外部 goroutine 均 WaitGroup 汇合；执行 trace 的 sync/sched profile 仅见预期互斥等待且测试正常结束 | 达标 |
| 刁钻边界 | 状态不被污染 | 空值/nil、重复 ConfigID、重复(Version,PublicName)、名称长度恰好 10/11 与 255 边界、时间恰好到期（`now==ValidUntil`）、过期与代际失效交叉注入（优先 `ErrRetryExpired`）、代际回退（安装与重试）、8 种损坏快照（坏 JSON/截断/翻字节/空信封/未知格式/nil/0x7f 填充）全部返回预期哨兵且代际/缓存/计数器不变 | 达标 |

独立 harness 轮次清单（报告 JSON 与 JSONL 轨迹在 `artifacts/acceptance/runs/`）：

- `manual-1/`：64×200，12,800 选中，0 错配；轮换 12,800（12,518 接受、282 因乱序取得更高代际被线性化拒绝，0 意外错误）；limit 640/640 + 串行 100/100；27,364 条 trace 事件；115ms。
- `race-1/`：race 构建同口径，12,800 选中 0 错误，574ms，无 race。
- `repeat/normal-1..5`：5 轮各 12,800 选中、limit 640/640，全部 `pass=true`。
- `repeat/race-1..2`：race 构建 64×150（9,600 选中/轮），limit 360/360。
- `heavy-race.json`：race 构建 64×500，32,000 选中 0 违规，limit 800/800 + 100/100，1,288ms。
- `runs/script-20261209-154437/`：一键脚本固化轮次（5 普通 + 2 race harness、全套 Go 测试、trace/profile、变异复现），`overall_fail=0`。

## 二、题面异常现象与根因闭合

| 可观测异常 | 根因层 | 本实现的闭合机制（`tls_ech_retry_config_gate.go`） |
| --- | --- | --- |
| 外层名与公开名只差一个后缀仍被选中，握手后身份暴露 | 名称匹配使用前缀/后缀/包含或归一化 | 解析器严格按线上布局解码并校验小写点分标签（拒绝大写、首尾点、空标签、非法字符）；`Select` 只做 `entry.PublicName != outerSNI` 精确相等，且外层名先过同一语法+`MaxPublicNameLen` 校验；后缀父域 `example.net` 对 `cover.example.net` 必然 `ErrOuterSNIMismatch` |
| 更旧的服务端配置被接受，选中回退旧版本 | 代际单调约束缺失/检查顺序错误 | 安装要求 `generation>0`、历史中未见；键已存在→`ErrDuplicateGeneration`，小于当前最高代际→`ErrGenerationRollback`；解析与名称上限校验全部在状态变更前完成，拒绝不动 `generation/lists/stats` |
| 重试代际可回退 | 重试代际只比安装代际或只比缓存 | `AcceptRetryConfigs` 要求 `Generation > g.generation` 且 `> g.retries[name].Generation`（过期但未删除的条目仍参与比较）；另有版本降级检查：重试最高版本不得低于当前代际中同名条目的最高版本，否则 `ErrDowngrade` |
| 缓存时间越过后仍复用 | 到期判定用 `After` 或不判定 | 窗口接受要求 `0 < ValidUntil-now <= MaxRetryLifetime`（严格晚于时钟、不超过寿命，等号允许）；使用时 `!now.Before(ValidUntil)` 即 `now>=ValidUntil` 判过期，`RetryCache` 对过期条目返回 `(zero,false)` 但保留条目，`UseRetryConfig` 返回 `ErrRetryExpired`；过期先于代际失效判定 |
| 快照恢复失败后原代际与缓存被清空 | 先清空/替换再校验 | `Restore` 先反序列化信封、校验 SHA-256、反序列化状态并做格式/版本/代际一致性/条目完整性/缓存绑定校验，全部通过后才在同一把锁内整体替换 `now/generation/lists/retries/stats/decisions`；任何失败返回 `ErrBadSnapshot` 且不触碰现态、不计数 |
| 轮换中同一次选中读到半新半旧、两个调用方拿到矛盾代际 | 无互斥线性化或多字段非原子更新 | 单一 `sync.Mutex` 串行化全部状态读写；安装在锁内一次性写入历史 map、更新 `generation`、清空决策缓存；`Select` 在同一临界区读取当前代际切片并返回值类型选择结果；所有导出读取返回深拷贝（`PublicKey`/`CipherSuites`/`Configs`）；历史代际永久保留，选择结果可经 `ConfigList(sel.Generation)` 回溯 |
| 超上限条目未 100% 拒绝 | 上限只在部分路径检查或先入库后拒绝 | `ParseECHConfigList(data, maxEntries)` 解码期间逐条计数，`len>maxEntries` 立即 `ErrConfigListLimit`；安装用 `MaxConfigEntries`，重试解析用 `MaxRetryEntries` 并把该哨兵映射为 `ErrRetryLimit`；压测中并发+串行共 1,540 次超限尝试全部拒绝且代际不变 |

## 三、并发与缓存设计

- 所有公开方法为指针接收者，共享状态只经 `g.mu` 访问；不存在锁嵌套（预锁的拒绝计数用独立短临界区），因此无死锁路径。
- `InstallConfigList` 把纯解析放在锁外（不碰门状态），进入锁后只做代际仲裁与原子发布，缩短临界区；`Snapshot` 在锁内深拷贝状态后于锁外序列化。
- 代际决策缓存 `decisions` 是题面允许的“代际快照缓存”权衡：键为 `(generation, outerSNI, offered 版本序列的大端 hex)`，只缓存成功决策；命中仍累加 `Stats.Selected`，保证计数器契约与可见测试的精确计数；轮换/恢复即重置，键本身也含代际，双重保证不会跨轮换生效。
- 重试缓存 `retries` 是按外层名的持久条目：过期不删除（供后续 Use 报 `ErrRetryExpired`），轮换后条目不删除但因 `Generation <= current` 在 Use 时返回 `ErrRetryGeneration`，`RetryCache` 仍可见（与官方 `TestRetryCacheStaleAfterRotation` 一致）。
- 快照格式：`{"payload": <状态 JSON>, "checksum": "<sha256(payload) hex>"}`；状态含格式标识/版本、时钟、最高代际、`map[gen][]ECHConfig` 历史、按名重试缓存、全部计数器；恢复时做常量时间校验和比较与语义校验。

## 四、复现命令（终端反复运行）

```bash
cd /home/admin/feedback-zhaoyang/uid74377
# 若默认 GOCACHE 只读（本容器即如此），指定 /tmp 缓存：
export GOCACHE=/tmp/ech74377-gocache GOPATH=/tmp/ech74377-gopath

go test ./...                       # 官方 15 用例 + 新增验收用例
go test -race ./... -count=1        # 竞态检测
go test ./... -count=20             # 重复稳定性
go test -race ./... -count=3 -shuffle=74377

# 一键完整验收（测试 + race + 5 普通/2 race 64 路压测 + trace/profile + 变异复现）
bash scripts/run_uid74377_acceptance.sh
# 最新一次固化运行日志与报告：artifacts/acceptance/runs/latest -> script-20261209-154437/

# 单独运行 64 路压测（JSONL 追踪 + JSON 报告）
go run ./acceptance/stress --workers 64 --iterations 200 \
  --trace /tmp/trace.jsonl --report /tmp/report.json

# 变异复现：在 /tmp 复制一份实现并注入 5 类缺陷，工具必须判 FAIL
bash scripts/run_buggy_repro.sh
```

证据索引：

- 基线（实现前 15/15 `not implemented`）：`artifacts/acceptance/runs/baseline-stub.log`
- 最终verbose 全绿：`artifacts/acceptance/runs/final-verbose.log`
- 一键脚本完整日志：`artifacts/acceptance/runs/script-console-final.log` 与 `artifacts/acceptance/runs/script-20261209-154437/`
- 代表性 64 路轨迹：`artifacts/acceptance/runs/manual-1/trace.jsonl`（27,364 事件，`"violation":1` 计数 0）、`artifacts/acceptance/runs/repeat/normal-1-trace.jsonl`、`artifacts/acceptance/runs/repeat/race-1-trace.jsonl`
- Go 执行 trace 与同步/调度 profile：`artifacts/acceptance/runs/script-20261209-154437/go-execution-trace.out`、`trace-sync.pprof`、`trace-sched.pprof`
- 变异复现证据：`artifacts/acceptance/buggy-repro/`（`buggy-report.json` 中 `pass=false, suffix_unexpected=256, limit_bad=300`；`buggy-go-test.log` 显示 9 个测试按预期失败；`buggy-trace.jsonl` 含 641 条违规事件）

## 五、变异反证（证明压测/采样/追踪确有检出能力）

在 `/tmp` 副本中对实现注入五类经典缺陷（补丁固化在 `scripts/bugpatches/p1..p5.patch`）：

1. `chooseExact` 改为 `strings.HasSuffix(PublicName, outerSNI)`（后缀绑定）；
2. 安装解析上限放宽 `MaxConfigEntries+1024`（上限旁路）；
3. 禁用安装代际回退拒绝（旧代际可覆盖当前代际）；
4. 禁用 Use 过期判定（过期缓存可复用）；
5. `Restore` 遇坏 JSON 时先清空代际与缓存（恢复失败污染状态）。

结果：变异 harness 退出码 1，报告 `pass=false`、`suffix_unexpected=256`、`limit_rejected=0/300`、85 次稳定名决策错误；变异 `go test ./...` 中官方 `TestSelectBindsPublicNameToOuterSNI`、`TestInstallConfigListRejectsGenerationConflicts`、`TestInstallConfigListEnforcesEntryAndNameLimits`、`TestRetryCacheExpiryAndRevoke`、`TestSnapshotRestoreAndFailureAtomicity` 及新增并发/边界用例全部按预期失败。同一 harness 对正确实现则多轮全绿——形成“红-绿”闭环。

## 六、变更文件

- `tls_ech_retry_config_gate.go`：由全部 `errNotImplemented` 桩实现为完整门（严格解析、精确绑定、代际/窗口/降级校验、互斥线性化、代际决策缓存、原子快照）。
- `tests/acceptance_64_stress_test.go`：新增 64 路轮换采样、快照损坏并发、边界矩阵三组验收测试。
- `tls_ech_retry_config_gate_cache_test.go`：白盒验证代际决策缓存的轮换/恢复失效。
- `acceptance/stress/main.go`：独立 64 路压测/采样/JSONL 追踪/JSON 报告工具。
- `scripts/run_uid74377_acceptance.sh`、`scripts/run_buggy_repro.sh`、`scripts/bugpatches/`：可重复终端验收与变异复现。
- `artifacts/acceptance/`：各轮日志、报告、轨迹、profile 与变异证据。

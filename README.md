# batch68-go-security-audit-retention-window

- 模块路径：`gsb/batch68-go-security-audit-retention-window`
- 包名：`task`
- 实现文件：`audit_retention_window.go`
- 核心类型：`AuditRetentionIndex`
- 用例目录：`tests/`

## 机制

审计事件按分片归组，每个分片有自己的窗口代际与状态。分片登记后处于开放窗口，追加事件只能落在开放窗口里；封窗把当前窗口收口，轮换窗口打开下一代，之后的新事件记在新一代上，旧一代的事件继续保留到分片过期。分片过期会把该分片名下的事件一次释放，并把事件额度还给全局预算；过期只对当前窗口代际生效，重复过期必须被拒绝。

分片目录与事件存储共用一份事件额度、一份索引级顺序号和一个保留代际。每次追加同时计入分片的事件数与全局事件数，事件标识全局唯一；过期与丢弃都会释放对应额度。过期分片记录在保留代际耗尽后由带预算的清理按登记顺序分批回收，每轮最多翻看配置允许的分片数，并从中断处继续；开放、封窗与尚未到期的过期分片保持原样。

快照是一份不透明的自包含冻结件，携带配置、保留代际、索引级顺序号、分片记录、事件记录与计数。用冻结件接续出来的实例，对追加、封窗、轮换、过期与继续清理给出与源实例相同的答案；损坏、截断或前后不一致的冻结件整份拒绝，当前状态不变。

## 可观测行为

- 事件很少时追加与清理都很快；规模上来后，单次追加、分片查询与每一轮清理明显变慢，常驻内存持续上涨。
- 同一个分片在两处同时过期时，两边都显示成功，删除计数多出一次。
- 分片已经封窗之后，仍然写得进新事件。
- 过期分片在一轮清理里被重复回收，账面分片数比实际少。
- 接续之后，接续前已经过期删除的事件又出现在分片列表里。

## 两个验收面

验收面一：同一个分片的并发过期只允许一处落定，另一处必须拿到明确的已过期答复，删除计数与剩余事件数只能减一次；窄输入下分片归属、窗口代际、登记顺序与过期时刻逐项可核对，空分片标识、空事件、超长标识、重复事件、越界批次与已封窗追加的拒绝率达到百分之百，接续之后不得把接续前已经过期删除的事件重新算作在账。

验收面二：十万条事件与一万个分片下，单次追加判定、单次分片窗口查询与单次事件查询的 p99 都不超过五毫秒、常驻内存不超过一百二十八兆，单次判定对事件存储与分片索引的访问各不超过一次。两个验收面互相制约，不得为压低判定耗时放宽同一分片的过期唯一性，也不得为保住唯一性把全部判定串行化而牺牲宽输入下的时延与内存。

## 对外方法

`NewAuditRetentionIndex` 返回可用对象；`Config`、`Generation`、`Shard`、`Shards`、`RecentShards`、`ShardEvents`、`PeekEvent`、`IndexSummary`、`ShardCount`、`EventCount`、`Sequence`、`LastSweep`、`Stats` 只读当前状态；`Configure`、`RotateGeneration`、`RegisterShard`、`DropShard`、`AppendEvent`、`AppendBatch`、`SealShard`、`RotateWindow`、`ExpireShard`、`Sweep`、`Verify`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行方式

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-security-audit-retention-window"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

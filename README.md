# batch68-go-game-pvp-matchmaking-pool

- 模块路径：`gsb/batch68-go-game-pvp-matchmaking-pool`
- 包名：`task`
- 实现文件：`pvp_matchmaking_pool.go`
- 核心类型：`Pool`
- 用例目录：`tests/`

## 机制

PvP 匹配池把段位配额表、排队票据表和放行租约表放在同一份共享状态里，三者共用修订号、单次翻看预算与材料段。入池按玩家、评分与段位校验后发出一张票据；重排在段位索引里换桶；取消把票据和索引条目一起移除；放行按等待最久优先，在段位配额内把票据成批转成带到期时刻的租约；续租推后到期；释放让玩家离池；回收把超时租约恢复到等待索引并把排队时间从回收时刻重新算起，同时清掉超过等待上限的票据。已结束的材料在压缩时折叠成基线。整个过程受单次翻看条数上限约束，实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 票据很少时放行很快，票据涨到十万张后单次放行明显变慢、常驻内存持续上涨，翻看票据数也随总量增长。
- 同一名玩家被两处同时入池时，两边都报成功，段位索引里却只留了一条。
- 取消掉的票据仍占着段位名额，段位人数与池子大小对不上。
- 已经放行的票据仍占着排队名额，放行判定因此提前耗尽配额。
- 租约到期回收之后，玩家的排队时间没有从回收时刻重新算起。

## 两个目标

- 目标一：票据、配额与租约一致。入池、取消、重排、放行、续租、释放与回收之后，玩家的票据视图、段位索引与计数必须互相对得上，已放行的票据不得再占排队名额；同一名玩家被两处同时入池时，只允许真正进入池子一次。
- 目标二：宽输入下的放行预算。票据扩展到十万张时，单次放行判定的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次判定翻看的票据数不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewPool` 返回可用对象；`Config`、`Divisions`、`TicketState`、`LeaseState`、`LeaseOf`、`PoolSize`、`ActiveLeases`、`DivisionSize`、`DivisionOf`、`EarliestTicket`、`LastAdmit`、`LastCompaction`、`PoolSummary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`RegisterDivision`、`Enqueue`、`Cancel`、`Reorder`、`Admit`、`Release`、`Renew`、`Expire`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-pvp-matchmaking-pool"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

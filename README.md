# batch68-go-game-auction-watchlist

- 模块路径：`gsb/batch68-go-game-auction-watchlist`
- 包名：`task`
- 实现文件：`auction_watchlist.go`
- 核心类型：`Watchlist`
- 用例目录：`tests/`

## 机制

拍卖关注表把拍品行、逐玩家关注行、按阈值排序的关注索引与出价提醒队列放在同一份共享状态里，三者共用修订号、单次出价翻看预算与材料段。登记拍品写入卖家、底价与关拍时刻；关注按阈值挂到该拍品的索引上；改阈值让关注在索引里换位；取消关注连同它的待发提醒一起摘掉；出价刷新最高价与领先者，并在翻看预算内把阈值低于新价的关注排成提醒；提醒可以只读摘录，也可以整批取走；关拍后不再接受关注与出价；整理折叠已取走的提醒。实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 关注很少时出价很快，关注涨到十万条后单次出价明显变慢、常驻内存持续上涨，翻看条目数也随总量增长。
- 同一名玩家在同一个拍品上被两路同时关注时，两边都报成功，关注人数却多算一份。
- 没越过阈值的关注也收到提醒。
- 取消关注后它的待发提醒还留在队列里。
- 整理之后已经被取走的提醒还能被列出来。

## 两个目标

- 目标一：关注与提醒一致。关注、改阈值、取消关注、出价与整理之后，拍品的关注人数、出价提醒索引与最高价必须互相对得上，未越过阈值的关注不得收到提醒，取消关注后它的待发提醒必须一起消失；同一名玩家在同一个拍品上被两路同时关注时，只允许真正记一次。
- 目标二：宽输入下的出价预算。关注扩到十万条时，单次出价判定的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次判定翻看的关注条目不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewWatchlist` 返回可用对象；`Config`、`AuctionInfo`、`Auctions`、`WatchState`、`WatchesOf`、`Watchers`、`WatcherCount`、`ReminderDigest`、`ReminderCount`、`HighBid`、`BidCount`、`LastBid`、`LastCompaction`、`Summary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`RegisterAuction`、`CloseAuction`、`Watch`、`Unwatch`、`Retune`、`RecordBid`、`TakeReminders`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-auction-watchlist"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

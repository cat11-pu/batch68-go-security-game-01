# batch68-go-game-fishing-spot-respawn

- 模块路径：`gsb/batch68-go-game-fishing-spot-respawn`
- 包名：`task`
- 实现文件：`fishing_spot_respawn.go`
- 核心类型：`RespawnBoard`
- 用例目录：`tests/`

## 机制

钓点板把钓点存量账本和区域品质索引放在同一份共享状态里，两者共用修订号、单次翻看预算与材料段。登记钓点时按品质档给出一份存量；收杆把存鱼换成产出，钓点转为空点并从品质索引中移除；刷新只接受空点，按上一档轮换到下一档重新补鱼，同时给触发刷新的玩家一份刷新奖励；更新把钓点搬到别的区域或品质档；注销把钓点从账本与区域索引一起摘除。区域索引按品质档维护存量计数与空点数，任何写入都同步更新。已结束的材料在压缩时折叠成基线。整个过程受单次翻看钓点数上限约束，实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 钓点很少时刷新很快，钓点涨到五万处后单次刷新明显变慢、常驻内存持续上涨，翻看钓点数也随总量增长。
- 同一处钓点被两处同时刷新时，两边都报成功，钓点只补了一次鱼，刷新奖励却发了两份。
- 还有存鱼的钓点也能被刷新，品质凭空跳级。
- 区域索引里可收杆的数量和实际对不上。
- 收杆之后钓点仍留在品质档里，区域空点数不涨。

## 两个目标

- 目标一：存量与品质索引一致。收杆、刷新、更新、注销与区域查询之后，钓点的存量视图、品质索引与计数必须互相对得上，没被钓空的钓点不得被刷新；同一处钓点被两处同时刷新时，只允许真正领取一次。
- 目标二：宽输入下的刷新预算。钓点扩展到五万处时，单次刷新判定的 p99 不超过五毫秒，常驻内存不超过六十四兆，单次判定翻看的钓点数不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewRespawnBoard` 返回可用对象；`Config`、`Regions`、`RegionState`、`RegionSpots`、`RegionTierCount`、`SpotState`、`StockedCount`、`EmptyCount`、`NextEmpty`、`SpotCount`、`LastCompaction`、`BoardSummary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`RegisterRegion`、`RegisterSpot`、`UpdateSpot`、`UnregisterSpot`、`Catch`、`Refresh`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-fishing-spot-respawn"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

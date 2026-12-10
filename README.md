# batch68-go-game-farming-harvest-window

- 模块路径：`gsb/batch68-go-game-farming-harvest-window`
- 包名：`task`
- 实现文件：`farming_harvest_window.go`
- 核心类型：`HarvestBoard`
- 用例目录：`tests/`

## 机制

收获窗口板把地块的收获窗口和区域三态索引放在同一份共享状态里，两者共用修订号、单次翻看预算与材料段。播种记录作物、成熟时刻与窗口关闭时刻；照料把成熟时刻与关闭时刻一起提前，但不改作物与产量；时钟推进按成熟时刻成批开窗、按关闭时刻成批把未收作物转成枯萎，窗口在关闭时刻的最后一刻仍然有效；收获只接受已经开且尚未关的地块，产出按作物登记时确定的产量计算，收完地块转为空地；清地随时可以丢弃未收作物。区域索引按生长、可收、枯萎三态维护计数，任何写入都同步更新。已结束的材料在压缩时折叠成基线。整个过程受单次翻看地块数上限约束，实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 地块很少时收获很快，地块涨到十万块后单次收获明显变慢、常驻内存持续上涨，翻看地块数也随总量增长。
- 同一块地被两处同时收获时，两边都报成功，产出却只记了一份。
- 窗口关闭之后系统里仍留着可以收获的标记。
- 收获过的地块又能在同一窗口里再收一次。
- 照料之后窗口关闭时刻没有跟着提前，作物在错误的时刻枯萎。

## 两个目标

- 目标一：窗口与地块索引一致。播种、照料、收获、清地与窗口推进之后，地块状态视图、区域索引与计数必须互相对得上，窗口未开或已经关闭的地块不得产出；同一块地被两处同时收获时，只允许真正收获一次。
- 目标二：宽输入下的收获预算。地块扩展到十万块时，单次收获判定的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次判定翻看的地块数不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewHarvestBoard` 返回可用对象；`Config`、`Crops`、`Regions`、`PlotState`、`HarvestWindow`、`RegionState`、`RegionPlots`、`ReadyCount`、`GrowingCount`、`WitheredCount`、`NextWindow`、`NextExpiry`、`PlotCount`、`LastCompaction`、`FarmSummary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`RegisterRegion`、`RegisterCrop`、`Plant`、`Tend`、`Harvest`、`Clear`、`Advance`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-farming-harvest-window"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

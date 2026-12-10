# batch68-go-game-quest-chain-progress

- 模块路径：`gsb/batch68-go-game-quest-chain-progress`
- 包名：`task`
- 实现文件：`quest_chain_progress.go`
- 核心类型：`Chain`
- 用例目录：`tests/`

## 机制

任务链跟踪器把链登记表、全局节点索引与逐链节点序列、逐玩家进度行放在同一份共享状态里，三者共用修订号、单次推进翻看预算与材料段。登记链时按顺序写入节点并把节点挂到所属链与位置上；开始把玩家放到第一条步骤；推进在当前位置累加进度，达到目标就完成该步骤并把溢出量承接给下一条步骤，走完最后一条步骤即整链完成；重置把玩家送回第一条步骤；放弃移除整条进度行；链上没有玩家时可以退役并从索引里摘掉全部节点；整理把已完成的进度行折叠掉。实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 节点很少时推进很快，节点涨到五万条后单次推进明显变慢、常驻内存持续上涨，翻看节点数也随总量增长。
- 同一名玩家在同一条任务链上被两路同时推进时，两边都报成功，进度却多记一份而步骤只完成一次。
- 已完成的进度行仍占着活跃名额，活跃数与实际对不上。
- 同一名玩家可以重复开始同一条链，链人数虚高。
- 整理之后已完成的行还能被列出来。

## 两个目标

- 目标一：进度与索引一致。开始、推进、重置、放弃与整理之后，玩家的进度视图、链节点索引与计数必须互相对得上，已完成的步骤不得再占推进名额，未走完的步骤不得提前算完成；同一名玩家在同一条任务链上被两路同时推进时，只允许真正记入一次。
- 目标二：宽输入下的推进预算。节点扩展到五万条时，单次推进判定的 p99 不超过五毫秒，常驻内存不超过六十四兆，单次判定翻看的节点条目不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewChain` 返回可用对象；`Config`、`Chains`、`ChainInfo`、`ChainNodes`、`NodeAt`、`ChainOfNode`、`Progress`、`ProgressOf`、`CurrentNode`、`ChainPlayers`、`ChainSize`、`ActiveCount`、`DoneCount`、`NodeCount`、`LastAdvance`、`LastCompaction`、`Summary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`RegisterChain`、`RetireChain`、`Start`、`Advance`、`Restart`、`Abandon`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-quest-chain-progress"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

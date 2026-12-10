# batch68-go-game-inventory-gem-socket

- 模块路径：`gsb/batch68-go-game-inventory-gem-socket`
- 包名：`task`
- 实现文件：`inventory_gem_socket.go`
- 核心类型：`GemBoard`
- 用例目录：`tests/`

## 机制

宝石镶嵌板把宝石登记表与物品孔位索引放在同一份共享状态里，二者共用修订号、绑定计数、颜色加成汇总与单次操作翻看预算。物品登记时按孔位数量建出空槽；宝石登记后处于未绑定状态；镶嵌把宝石绑定写入指定孔位，同时更新物品的已占孔位数、颜色计数与总等级；取下把宝石退回未绑定并回退汇总；熔炼只允许移除未绑定宝石；封存只允许没有绑定宝石的物品，封存后不得再镶嵌；整理把已封存物品从孔位索引里摘除。实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 孔位与宝石很少时镶嵌很快，涨到五万条后单次镶嵌明显变慢、常驻内存持续上涨，翻看条目数也随总量增长。
- 同一件物品的同一个孔位被两路同时镶嵌时，两边都报成功，绑定计数却多算一份。
- 已占用的孔位还能再塞进一颗宝石，宝石被标成已绑定却找不到归属。
- 取下宝石后颜色加成没有回落，物品总等级对不上。
- 封存之后物品仍能被镶嵌；整理之后已封存的物品还能被列出来。

## 两个目标

- 目标一：孔位与归属一致。物品登记、宝石登记、镶嵌、取下、熔炼、封存与整理之后，单件物品的孔位视图、宝石归属与颜色加成计数必须互相对得上，已占用的孔位不得再被镶嵌，已绑定的宝石不得再进第二个孔位，封存后物品不得再镶嵌；同一件物品的同一个孔位被两路同时镶嵌时，只允许真正占住一次。
- 目标二：宽输入下的镶嵌预算。孔位与宝石扩到五万条时，单次镶嵌判定的 p99 不超过五毫秒，常驻内存不超过六十四兆，单次判定翻看的孔位条目不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewGemBoard` 返回可用对象；`Config`、`ItemInfo`、`GemInfo`、`GemAt`、`SocketAt`、`ItemSockets`、`GemsOfItem`、`ItemBonus`、`Items`、`Gems`、`SocketCount`、`BoundCount`、`ItemCount`、`GemCount`、`LastSocket`、`LastCompaction`、`Summary`、`Stats`、`Generation` 只读当前状态；`Configure`、`RegisterItem`、`RegisterGem`、`SocketGem`、`UnsocketGem`、`MeltGem`、`SealItem`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-inventory-gem-socket"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

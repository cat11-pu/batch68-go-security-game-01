# batch68-go-game-trade-request-queue

- 模块路径：`gsb/batch68-go-game-trade-request-queue`
- 包名：`task`
- 核心类型：`TradeQueue`
- 实现文件：`trade_request_queue.go`
- 用例目录：`tests/`

## 机制

交易请求队列把待处理请求、开放会话与成对索引放在同一份共享状态里，三者共用修订号、单次翻看预算与材料段。提交只登记一条待处理请求并占用这一对玩家的索引；撤回与拒绝把请求结束并释放索引；接受把请求转成开放会话；结算与中止关闭会话并释放索引，之后同一对玩家可以重新提交。到期回收按配置的单个时间上限成批结束请求。已结束的队列材料在压缩时折叠成每条存活请求一条基线，材料段合并，修订号前进；单次操作翻看的条目数受配置上限约束。整个实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 请求积压增加后，单次回收的工作量与常驻内存明显上升。
- 同一条请求被两处同时确认时，两边都可能报成功，成对索引被消耗两次。
- 撤回之后，成对索引仍然认为这一对玩家有待处理请求。
- 过期清理之后，队列位置出现空洞，新提交的位置与队列深度对不上。
- 结算之后，同一对玩家再也提交不了新请求。

## 两个目标

- 目标一：队列一致。提交、撤回、接受、拒绝、结算与回收之后，队列位置、成对索引与计数必须互相对得上；同一条请求无论被确认几次只允许开出一个会话，已经结束的请求不得再次生效。
- 目标二：宽输入下的回收预算。待处理请求扩展到五万条时，单次回收的 p99 不超过五毫秒，常驻内存不超过六十四兆，单次翻看条目数不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewTradeQueue` 返回可用对象；`Config`、`Session`、`LookupRequest`、`PendingFor`、`PairLookup`、`Position`、`Depth`、`LastCompaction`、`QueueSummary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`Submit`、`Withdraw`、`Accept`、`Decline`、`Complete`、`Abort`、`Sweep`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-trade-request-queue"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

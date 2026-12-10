# batch68-go-game-auction-refund-ledger

- 模块路径：`gsb/batch68-go-game-auction-refund-ledger`
- 包名：`task`
- 实现文件：`auction_refund_ledger.go`
- 核心类型：`RefundLedger`
- 用例目录：`tests/`

## 机制

拍卖退款账把订单表、退款表、买家索引与卖家索引放在同一份共享状态里，它们共用修订号、待退总额与单次操作翻看预算。订单登记时记下成交金额与退款截止时刻，并按买家与卖家挂进索引；退款受理先占用订单的待退额度，累计待退与已退不得超过订单金额；审核通过把待退转为已退并写入结算时刻；驳回把占用退回；过期回收把超过截止仍未处理的申请整批退回，并按预算逐轮处理；整理把已无待退且最后活动早于阈值的订单连同退款记录一起摘除。实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 订单很少时退款受理很快，涨到十万条后单次受理明显变慢、常驻内存持续上涨，翻看条目数也随总量增长。
- 同一张订单被两路同时申请退款时，两边都报成功，待退金额合计超过订单金额。
- 超过剩余额度的退款也能被受理，订单的可退金额被算成负数。
- 同一笔退款审核通过后还能再次放款，已退金额多记一份。
- 驳回退款或过期回收之后待退占用没有释放；整理之后仍在退款中的订单被清掉。

## 两个目标

- 目标一：订单与退款账一致。订单登记、退款受理、审核通过、驳回、过期回收与整理之后，订单的已退金额、待退金额与退款状态索引必须互相对得上，超过剩余额度的退款不得被受理，同一笔退款只能放款一次，同一张订单的待退与已退之和不得超过订单金额；同一张订单被两路同时申请退款时，两笔占用合计不得超过剩余额度，越过的那一路必须被拒绝。
- 目标二：宽输入下的受理预算。订单与退款扩到十万条时，单次退款受理判定的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次判定翻看的订单与退款条目不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewRefundLedger` 返回可用对象；`Config`、`OrderInfo`、`RefundInfo`、`OrderRefunds`、`BuyerOrders`、`SellerOrders`、`Refundable`、`PendingTotal`、`RefundedTotal`、`PendingCount`、`RefundCount`、`OrderCount`、`LastRefund`、`LastExpire`、`LastCompaction`、`Summary`、`Stats`、`Generation` 只读当前状态；`Configure`、`RegisterOrder`、`RequestRefund`、`ApproveRefund`、`RejectRefund`、`ExpireRequests`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-auction-refund-ledger"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

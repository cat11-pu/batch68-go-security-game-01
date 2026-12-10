# batch68-go-security-oauth-device-code-ledger

- 模块路径：`gsb/batch68-go-security-oauth-device-code-ledger`
- 包名：`task`
- 实现文件：`oauth_device_code_ledger.go`
- 核心类型：`Ledger`
- 用例目录：`tests/`

## 机制

设备码授权把设备码与用户码两条索引、每客户端待办队列与批准后的令牌签发放在同一份共享状态里，三者共用修订号、设备码预算、每客户端待办预算与单次翻看预算。签发同时落设备码与用户码两个键；轮询按用户码回状态、按间隔降速并累计轮询次数；批准与拒绝只在待授权时生效；兑换只接受已批准且未过期的设备码，签发一次令牌并把该码从待办索引摘除；撤销与到期清理把两个键与待办条目一起移除。整个过程受单次翻看条目上限约束，实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 设备码只有几十个时轮询与兑换都很快，记录涨到五万条后单次判定明显变慢、常驻内存持续上涨，翻看的条目数也随总量增长。
- 同一个设备码被两处同时兑换时，两边都报成功，令牌却只该发出一枚。
- 设备码过期后仍偶尔能批准，用户码索引里的过期记录没有被清理。
- 轮询过快没有被降速，待办索引与客户端计数长期对不上。
- 已经兑换的记录仍然显示待授权，重复兑换不会得到明确拒绝。

## 两个目标

- 目标一：设备码与待办索引一致。签发、轮询、批准、拒绝、兑换、撤销与到期清理之后，单个设备码的状态、用户码索引与客户端待办索引必须互相对得上，一个设备码只允许兑换一次；同一个设备码被两处同时兑换时，只允许真正兑换一次。
- 目标二：宽输入下的判定预算。设备码与用户码记录扩展到五万条时，单次轮询判定与单次兑换判定的 p99 不超过两毫秒，常驻内存不超过六十四兆，单次判定翻看的索引条目不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewLedger` 返回可用对象；`Config`、`Clients`、`Lookup`、`CodeOf`、`PendingOf`、`OldestPending`、`LastExpiry`、`LastCompaction`、`Summary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`RegisterClient`、`Issue`、`Poll`、`Approve`、`Deny`、`Exchange`、`Expire`、`Revoke`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-security-oauth-device-code-ledger"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

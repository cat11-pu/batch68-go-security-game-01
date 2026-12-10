# batch68-go-game-chat-rate-window

- 模块路径：`gsb/batch68-go-game-chat-rate-window`
- 包名：`task`
- 实现文件：`chat_rate_window.go`
- 核心类型：`ChatWindow`
- 用例目录：`tests/`

## 机制

聊天限流窗口把每个用户的发送额度、频道索引和逻辑时钟放在同一份共享状态里。每个用户按时间片持有一份固定额度的发送配额，发送消耗一份配额，退还把已消耗的配额放回窗口，重置把整个窗口清空；逻辑时钟推进时，超出窗口跨度的旧配额自然滚出。用户第一次发送时进入频道索引，换频道时索引随之迁移；整理会丢弃已经空闲的窗口并压缩索引。单次发送判定受配置的比较上限约束，整个实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 窄规模下额度与计数都正常，用户规模一上来单次发送就明显变慢、内存持续上涨。
- 同一个用户同时发两条消息，两条都通过而额度只扣了一份。
- 时间推进之后，早已过期的消息仍然占着额度。
- 整理之后，频道里已经空闲的用户还能被列出来。

## 两个目标

- 目标一：配额一致。发送、退还、重置与时间推进之后，单个用户的已用额度、剩余额度与频道索引必须互相对得上；同一用户在同一窗口内的并发发送不得越过额度，超出部分只能被拒绝；重复、空字段与未知用户的请求一律被拒绝且计数不变。
- 目标二：宽输入下的判定预算。用户规模扩展到十万时，单次发送判定的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次判定不超过配置的比较上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewChatWindow` 返回可用对象；`Config`、`LastSweep`、`Window`、`Remaining`、`Entry`、`ChannelUsers`、`ChannelCount`、`UserCount`、`Stats`、`Summary`、`Now`、`Generation` 只读当前状态；`Reconfigure`、`Send`、`Refund`、`Reset`、`Advance`、`Sweep`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-chat-rate-window"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

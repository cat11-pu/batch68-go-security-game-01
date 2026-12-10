# batch68-go-security-oauth-code-redemption

- 模块路径：`gsb/batch68-go-security-oauth-code-redemption`
- 包名：`task`
- 实现文件：`oauth_code_redemption.go`
- 核心类型：`AuthCodeRedemptionLedger`
- 用例目录：`tests/`

## 机制

OAuth 授权码一次性兑换账本把客户端、授权码记录、按客户端索引、按主体索引与待兑换队列放在同一份共享状态里，共用授权码上限、单客户端配额、代际、事件序号、时钟与过期清理预算。客户端登记后可签发授权码；每条授权码绑定主体、回跳地址、PKCE 挑战与范围，记录签发时刻与到期时刻。兑换时依次校验客户端、回跳地址、校验串与单次性，成功只签发一枚访问令牌并把授权码移出待兑换队列；拒绝兑换显式关闭授权码；撤销可按授权码进行，也可按主体批量关闭待兑换授权码；过期清理按预算分批移除到期记录，并同步收缩客户端索引、主体索引与待兑换队列。所有视图、索引与计数都从同一份账目派生，实例可整体保存与恢复，快照对调用方不透明。

## 题面

同一个授权码被两路请求几乎同时兑换，两边都换到了访问令牌，账本里的已兑换计数却只该增加一次。验收面一：授权码的签发、兑换、拒绝、撤销与过期清理之后，授权码视图、按客户端的索引、按主体的索引与待兑换队列必须互相对得上，一个授权码只允许成功兑换一次，同一个授权码也只允许挂在一个客户端与一个主体的索引里；客户端不符、回跳地址不符、校验串不符、重复兑换、已拒绝、已撤销、已过期与未知授权码都必须被明确拒绝且不改变既有账目与计数。验收面二：授权码累计到十万条时，单次兑换判定与单次过期清理判定的 p99 不超过五毫秒，常驻内存不超过六十四兆，单次判定比较的索引条目不超过八条且不随总量增长；两个目标必须同时满足，不得为达成其中一个而牺牲另一个。可观测异常现象：授权码只有几十条时兑换与清理都很快，累计到十万条后单次判定变慢、内存持续上涨，比较的条目数也随总量增长；同一个授权码的两路兑换同时到达时都返回成功，签发的令牌变成两枚，已兑换计数多一；被拒绝或被撤销的授权码仍能出现在待兑换队列里；过期清理之后按客户端与按主体的索引条数没有同步收缩，客户端的授权码数与待兑换数也停在清理前。

两个目标互相制约，必须同时满足。

## 对外方法

`NewAuthCodeRedemptionLedger` 返回可用对象。`Config`、`Generation`、`Now`、`Client`、`Clients`、`ClientCount`、`Code`、`CodesOfClient`、`CodesOfSubject`、`Pending`、`PendingOfClient`、`ClientCodeCount`、`SubjectCodeCount`、`PendingCount`、`CodeCount`、`LastExpiry`、`Summary`、`Stats` 只读当前状态；`Configure`、`AdvanceTo`、`RegisterClient`、`Issue`、`Redeem`、`DenyRedemption`、`Revoke`、`RevokeSubject`、`Expire`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-security-oauth-code-redemption"
export GOCACHE=/home/admin/.cache/author-code
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

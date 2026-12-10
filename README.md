# batch68-go-security-saml-session-index

- 模块路径：`gsb/batch68-go-security-saml-session-index`
- 包名：`task`
- 实现文件：`saml_session_index.go`
- 核心类型：`SessionStore`
- 用例目录：`tests/`

## 机制

SAML 会话索引把会话表、按主体归组的会话索引与断言到会话的反查索引放在同一份共享状态里，三者共用修订号、会话预算、每主体预算、断言预算与单次翻看预算。创建同时落会话、主体索引与首个断言；续接给同一会话追加断言并把新断言挂进反查索引；注销按会话摘掉全部断言、清掉主体条目并留下关闭标记；按主体批量注销逐会话走同一路径；到期清理移除到期的会话并连带清掉断言。整个过程受单次翻看条目上限约束，实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 会话只有几十条时注销与清理都很快，记录涨到十万条后单次判定明显变慢、常驻内存持续上涨，翻看的条目数也随总量增长。
- 同一个会话被两处同时注销时，两边都报成功，断言索引里却还留着记录。
- 会话到期之后仍偶尔能续接断言，到期判定与清理结果对不上。
- 按主体批量注销只清掉了会话，主体的断言索引没有跟着收缩。
- 已经注销的会话再次注销不会得到明确拒绝，关闭标记与主体索引长期不一致。

## 两个目标

- 目标一：会话与两个索引一致。创建、续接、注销、按主体批量注销与到期清理之后，单个会话的视图、断言索引与主体索引必须互相对得上，一条断言只允许挂在一个会话上；同一个会话被两处同时注销时，只允许真正注销一次。
- 目标二：宽输入下的判定预算。会话与断言记录扩展到十万条时，单次注销判定与单次到期清理判定的 p99 不超过两毫秒，常驻内存不超过一百二十八兆，单次判定翻看的索引条目不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewSessionStore` 返回可用对象；`Config`、`SessionOf`、`SessionByAssertion`、`SessionsOf`、`Subjects`、`SubjectCount`、`AssertionCount`、`ActiveSessions`、`SoonestExpiry`、`LastExpiry`、`LastCompaction`、`Summary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`Create`、`Reissue`、`Logout`、`RevokeSubject`、`Expire`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-security-saml-session-index"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

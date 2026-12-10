# batch68-go-security-saml-assertion-cache

- 模块路径：`gsb/batch68-go-security-saml-assertion-cache`
- 包名：`task`
- 实现文件：`saml_assertion_cache.go`
- 核心类型：`AssertionCache`
- 用例目录：`tests/`

## 机制

SAML 断言缓存把服务提供方、断言记录、会话记录、主体会话索引与提供方会话索引放在同一份共享状态里，共用同一份代际、编号、时钟与清理预算。登记服务提供方后，断言接收会先检查该断言是否已经被缓存过，同一条断言只允许接收一次；接收成功时同时写入断言记录、会话记录与两个会话索引，断言与会话共享同一个到期时刻。单条会话可以撤销，按主体撤销会结束该主体所有仍然活跃的会话；清理按断言接收顺序与配置预算分批推进，移除已过期的断言及其会话，未过期的断言即使会话已撤销也保留，继续拦截重放。配置变更推进代际，合法快照恢复到新实例后，服务提供方、断言、会话、索引、时钟与计数都能继续推进。

## 可观测行为

- 断言只有几十条时接收和查询都很快，涨到十万条后单次接收变慢、常驻内存持续上涨。
- 同一条断言被两路同时接收时，两边都报成功，会话数多记一份。
- 撤销会话之后同一条断言仍能被再次接收，重放缓存形同虚设。
- 主体会话数与实际记录对不上，提供方会话索引也没有同步收缩。
- 清理一轮翻看的条目随断言总量增长，配置预算形同虚设。

## 两个目标

- 目标一：断言与会话一致。断言缓存与会话索引必须共用同一份缓存顺序、时钟与编号，同一条断言只能被接收一次，接收后的断言记录、会话记录、主体会话索引、提供方会话索引与计数必须互相对得上；空标识、重复提供方、未知提供方、重复断言、超过断言容量、超过主体会话上限、未知会话与已撤销会话必须被拒绝且不改变既有记录。
- 目标二：宽输入下的缓存预算。断言达到十万条时，单次接收判定、单次主体会话查询、单次提供方会话查询与单轮清理的 p99 不超过两毫秒，常驻内存不超过一百二十八兆；每轮清理最多翻看配置规定的断言条数，断言再多也不得抬高单轮开销。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

构造函数返回可用对象。`Config`、`Generation`、`Now`、`Provider`、`Providers`、`ProviderCount`、`Assertion`、`Assertions`、`AssertionCount`、`SubjectAssertions`、`ProviderAssertions`、`Session`、`Sessions`、`ProviderSessions`、`SessionCount`、`LastSweep`、`Stats` 只读当前状态；`Configure`、`AdvanceTo`、`RegisterProvider`、`AcceptAssertion`、`RevokeSession`、`RevokeSubject`、`Sweep`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-security-saml-assertion-cache"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

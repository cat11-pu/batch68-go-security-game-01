# batch68-go-security-policy-decision-cache

本批按 15 条测试模板。

- 模块路径：`gsb/batch68-go-security-policy-decision-cache`
- 包名：`task`
- 实现文件：`policy_decision_cache.go`
- 核心类型：`PolicyDecisionCache`
- 用例目录：`tests/`

## 题目

带策略版本的授权决策缓存。策略由有序规则组成，规则按主体、资源与动作匹配，先命中的规则决定允许或拒绝，未命中默认拒绝。每次决策带策略版本；切换策略后旧结论保留在缓存里继续占用容量，但不得再被当成当前版本的答案。缓存有条目上限，超出时按写入顺序淘汰最旧条目。

题面以场景起笔：凌晨的策略切换窗口里，新拒绝规则推上去后，前几秒按新规则拒绝，随后同一批请求又返回旧的放行结论；并发推送与查询交错时，一次切换被后到的查询覆盖，版本号回退；把切换前后的检查点重新装回去，旧版本允许、新版本拒绝的请求重新被放行。

两个目标：

- 目标一：策略版本与决策结论必须正确。切换后旧结论不得命中，旧版本切换必须拒绝，无效请求必须拒绝，检查点恢复后每条结论仍绑定其计算时的策略版本；不自洽的检查点整次拒绝且当前状态不变。
- 目标二：每次决策最多一次缓存查找，缓存条目不超过配置上限，不出现无界增长。两个目标互相制约，不得为达成一个牺牲另一个。

## 共享状态

1. 策略：版本号与有序规则表。
2. 决策缓存：请求键、允许或拒绝结论，以及该结论计算时所用的策略版本。
3. 写入顺序，用于条目超限时淘汰最旧条目。
4. 全局代际，安装、切换与恢复后严格前进。
5. 统计：决策、允许、拒绝、命中、未命中、切换、淘汰、拒绝请求、恢复，以及缓存条目数。

## 导出方法

```go
NewPolicyDecisionCache(cfg CacheConfig) *PolicyDecisionCache
Config() CacheConfig
Configure(cfg CacheConfig) error
Generation() uint64
PolicyVersion() uint64
InstallPolicy(p Policy) error
SwitchPolicy(p Policy) error
Decide(req AccessRequest) (AccessDecision, error)
Lookup(req AccessRequest) (AccessDecision, bool)
Invalidate(subject string) (int, error)
Purge() error
Stats() CacheStats
Snapshot() ([]byte, error)
Restore(data []byte) error
```

`Configure`、`InstallPolicy`、`SwitchPolicy`、`Decide`、`Invalidate`、`Purge`、`Snapshot`、`Restore` 在桩状态下返回 `errNotImplemented`；构造函数与只读方法返回可用对象或当前字段。

## 行为要求

1. 配置：条目上限与规则上限必须为正，非法配置返回 `ErrBadConfig`；合法配置替换边界，条目超出新上限时按写入顺序淘汰到上限。
2. 初始策略：首次发布要求版本号大于零且当前没有策略，规则数不超过配置上限、每条规则三个字段非空；违反返回 `ErrInvalidArgument`。首次发布清空缓存并推进代际。
3. 策略切换：当前必须已有策略，新版本必须严格大于当前版本，否则返回 `ErrStalePolicy`；规则校验同上。切换成功推进版本与代际并增加切换计数，但不清空旧条目；旧条目继续占用容量，只有版本等于当前策略版本的条目可以被命中。
4. 决策：主体、资源与动作均不得为空，违反返回 `ErrInvalidArgument`；没有策略时返回 `ErrNoPolicy`；这两类失败不增加缓存查找计数。正常决策对每次请求恰好做一次缓存查找：命中且条目版本等于当前策略版本时直接返回并标记为缓存命中；否则按当前策略顺序匹配第一条规则，未命中默认拒绝，把结论连同当前策略版本写入缓存并标记为未命中。
5. 规则匹配：规则字段等于请求字段或为通配符即视为匹配；同一请求同时命中多条规则时，排在前面的规则优先。允许与拒绝都按同一规则顺序判定。
6. 容量：新请求写入时若缓存已达条目上限，先淘汰写入顺序最旧的条目并增加淘汰计数；已存在的旧版本条目被新结论替换时不算淘汰。`Invalidate` 按主体删除全部条目并返回删除条数，`Purge` 清空全部条目。
7. 查询：`Lookup` 只返回版本等于当前策略版本的条目，不计算、不写入、不增加决策或查找计数。
8. 检查点：序列化版本、代际、当前策略、全部缓存条目及其策略版本、累计统计。检查点必须保留每条结论与策略版本的绑定关系。
9. 恢复：只接受版本 1；策略版本大于零、规则合法、条目不重名、条目版本大于零且不大于检查点策略版本、条目数不超过条目上限，任一不满足返回 `ErrBadSnapshot` 且当前策略、缓存、代际与计数逐项不变。恢复成功后整体替换状态，代际取当前代际与检查点代际较大者加一，恢复计数加一。
10. 并发：发布、切换、决策、清理与恢复可并发调用；写入缓存的结论必须绑定其计算时读取到的策略版本，最终生效的策略版本不得回退，不得丢失已成功的切换。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-2p/batch68-go-security-policy-decision-cache"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条测试全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

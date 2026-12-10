# batch68-go-security-jwt-revocation-index

- 模块路径：`gsb/batch68-go-security-jwt-revocation-index`
- 包名：`task`
- 实现文件：`jwt_revocation_index.go`
- 核心类型：`RevocationIndex`
- 用例目录：`tests/`

## 机制

JWT 撤销索引把令牌目录、撤销记录和代际索引放在同一份共享状态里。令牌登记在当前代际，状态从活动开始：放行会把令牌一次性用掉，撤销会把令牌永久置为不可用，两条路径都只能成功一次；检查只读取当前状态与代际归属并给出放行、已撤销、已用掉或已过期代际的结论。轮换打开新代际，旧代际的令牌全部过期；清理按保留代际数丢弃旧代际的令牌记录与撤销记录，代际索引同步收缩。单次判定受配置的比较上限约束，整个实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 窄规模下状态与计数都正常，条目一多单次判定就明显变慢、内存持续上涨。
- 同一个令牌编号同时被撤销和放行，两边都报成功。
- 轮换之后，旧代际里已经撤销的编号又能被放行。
- 清理之后，本应保留的撤销记录提前消失。

## 两个目标

- 目标一：状态一致。撤销、放行、轮换与清理之后，每个令牌编号的状态、撤销原因与代际归属必须互相对得上；同一令牌编号并发撤销与放行只能有一方成功，已撤销的编号不得再被放行；重复、空与未知的请求一律被拒绝且计数不变。
- 目标二：宽输入下的判定预算。条目扩展到十万时，单次判定 p99 不超过两毫秒，常驻内存不超过一百二十八兆，单次判定不超过配置的比较上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewRevocationIndex` 返回可用对象；`Config`、`Lookup`、`Revocation`、`LastPurge`、`EpochCount`、`Epochs`、`TokenCount`、`RevocationCount`、`Stats`、`Summary`、`Generation` 只读当前状态；`Reconfigure`、`Issue`、`Revoke`、`Redeem`、`Check`、`Rotate`、`Purge`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-security-jwt-revocation-index"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。

# batch68-go-security-cert-pin-wide

- 模块路径：`gsb/batch68-go-security-cert-pin-wide`
- 包名：`task`
- 实现文件：`cert_pin_wide.go`
- 核心类型：`PinTrustStore`
- 用例目录：`tests/`

## 机制

证书指纹信任库把主机索引、每主机策略代际与指纹记录放在同一份共享状态里。新增登记一条存活指纹并推进主机代际与全局代际；校验按指纹摘要定位，对照当前存活集给出接受、退役或不匹配，并记录本次比较次数；退役把一条存活指纹转为退役，整机退役把该主机全部存活指纹转为退役；轮换在同一临界区内退役旧存活集并提升一条新指纹；整组替换校验列表后整体替换存活集。已退役记录与轮换历史在压缩时折叠成每主机的存活基线，全局代际前进。整个实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 指纹越存越多，单次校验的工作量与常驻内存明显上升。
- 轮换之后，旧指纹仍然能通过校验。
- 轮换进行中，校验与轮换两边都报成功。
- 退役一条指纹后，同一主机的其他指纹也失效。
- 压缩之后，已经退役的指纹重新可用。

## 两个目标

- 目标一：策略一致。轮换、退役、整组替换与压缩之后，存活集、退役集、策略代际与校验结论必须互相对得上；已经退役的指纹不得再通过，同一主机的轮换与校验同时发生只能得到一个结论。
- 目标二：宽输入下的校验预算。指纹扩展到一万条时，单次校验的 p99 不超过两毫秒，常驻内存不超过三十二兆，单次比较次数不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewPinTrustStore` 返回可用对象；`Config`、`Policy`、`Pins`、`LiveCount`、`HostGeneration`、`Generation`、`LastCompaction`、`PinSummary`、`Stats`、`Hosts` 只读当前状态；`Reconfigure`、`AddPin`、`RetirePin`、`RetireHost`、`Rotate`、`ReplacePolicy`、`Verify`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-security-cert-pin-wide"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
